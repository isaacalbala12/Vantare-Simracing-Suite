package calendar

import (
	"testing"
	"time"

	"vantare/core/internal/hubhost/localtime"
	"vantare/core/internal/ipc"
)

// armedAuto es un plan automático instalado un segundo antes de su ventana.
func armedAuto(now time.Time) *launches {
	l := &launches{}
	l.install(binding{plan: Plan{ArmID: "a", Mode: LaunchMode{Kind: "alerts"}}, since: now.UnixMilli() - 1000}, clockOf(now))
	return l
}

func TestAutomaticLaunchNeverRepeatsNorRunsLate(t *testing.T) {
	now := time.UnixMilli(monday)
	due := []candidate{{"daily", monday + leadMs}}
	l := armedAuto(now)
	if l.takeDue(due, clockOf(now)) == nil {
		t.Fatal("tocaba")
	}
	if l.takeDue(due, clockOf(now.Add(time.Second))) != nil {
		t.Error("repetido")
	}
	l = armedAuto(now)
	l.automatic.since = monday - day
	if f := l.takeDue([]candidate{{"daily", monday - 1000}}, clockOf(now)); f != nil {
		t.Error("salida ya pasada", f.candidate)
	}
}

func TestAMissedLaunchExpiresUnsent(t *testing.T) {
	now := time.UnixMilli(monday)
	series, at := "once", monday-1000
	l := &launches{}
	l.armed = &binding{plan: Plan{Mode: LaunchMode{Kind: "once", SeriesID: &series, StartAt: &at}}, deadline: now.Add(-time.Hour)}
	if f := l.takeDue(nil, clockOf(now)); f != nil || l.armed != nil || l.change == nil || l.change.Reason != "expired" {
		t.Fatal(f, l.change)
	}
}

func TestAWallClockSetBackDisarms(t *testing.T) {
	_, h, f := world(t)
	now := h.now
	l := &launches{}
	l.install(binding{plan: Plan{ArmID: "a", Mode: LaunchMode{Kind: "alerts"}}, generation: generation, instance: "resident-1",
		since: now.UnixMilli()}, clockOf(now))
	in := inputs{scope: scope{status: h.status}, resident: f.resident, alertsReady: true, autoEnabled: true}
	l.step(in, clock{now.UnixMilli() - 3600_000, now.Add(time.Second)})
	if l.change == nil || l.change.Reason != "clockChanged" {
		t.Fatal(l.change)
	}
}

// armedForNoon deja armada la salida de las 12:00 a punto de lanzarse.
func armedForNoon(t *testing.T) (*Module, *host, *fakeLauncher) {
	t.Helper()
	m, h, f := world(t)
	noon := monday + 12*3600_000
	h.now = time.UnixMilli(noon - leadMs - 1000)
	if _, err := armOnce(m, h, noon); err != nil {
		t.Fatal(err)
	}
	return m, h, f
}

func TestClosingDisarms(t *testing.T) {
	m, h, _ := armedForNoon(t)
	if err := m.Closing(h); err != nil || m.launch.active() || m.launch.change.Reason != "hubClosed" {
		t.Fatal(err, m.launch.change)
	}
}

// El permiso se vuelve a mirar al lanzar, no solo al armar.
func TestThePolicyIsCheckedAgainWhenFiring(t *testing.T) {
	m, h, f := armedForNoon(t)
	h.policy.State.Kind = ipc.AccessStateExpired
	h.now = h.now.Add(time.Second)
	if err := m.Tick(h); err != nil || len(f.sent) != 0 {
		t.Fatal(err, f.sent)
	}
	if p := m.launch.latest.Progress; p.Kind != "notSent" || *p.Reason != "rightsLost" {
		t.Fatal(p)
	}
}

func TestNoNoticeBeforeItsTimeNorAfterTheClockGoesBack(t *testing.T) {
	s, base := setup(t)
	put(t, base, alertsFile, `{"leadMin":10,"bands":[{"seriesId":"daily","from":0,"to":1440}]}`)
	s.loadConfig()
	s.cacheCurrent(monday)
	// El aviso de la 01:00 toca a las 00:50: a las 00:49:30 aún no.
	early := monday + 49*minute + 30_000
	if got := due(s.cached, &s.config.Alerts, early, early-1000, false, localtime.Of(time.UTC)); len(got) != 0 {
		t.Error("antes de hora", got[0].at)
	}
	var n scheduler
	clock := time.Now()
	from, _ := dateMillis(s.cached.ValidFrom)
	week := monday + 3600_000
	n.tick(s.cached, &s.config.Alerts, week, clock, true, false, localtime.Of(time.UTC))
	n.pendingWeek = &Notice{Kind: "week", From: &from, ExpiresAt: week + noticeTTL}
	if got := n.tick(s.cached, &s.config.Alerts, week-60_000, clock.Add(2*time.Second), true, false, localtime.Of(time.UTC)); len(got) != 0 {
		t.Error("reloj atrasado", got)
	}
}

func TestWeekdayBandsSkipTheWeekend(t *testing.T) {
	hourly := &Series{ID: "daily", Recurrence: Recurrence{Kind: "interval", IntervalMinutes: 60}}
	p := &Schedule{ValidFrom: "2026-10-01T00:00:00Z", ValidUntil: "2026-10-20T00:00:00Z"}
	alerts := &Alerts{Bands: []Band{{"daily", 0, 1440, "weekdays", "each"}}}
	// El 9 de octubre de 2026 es viernes; el 10, sábado.
	for day, want := range map[int]int{9: bandCause, 10: noCause} {
		at := time.Date(2026, 10, day, 12, 0, 0, 0, time.UTC).UnixMilli()
		if got := causeOf(p, hourly, at, alerts, localtime.Of(time.UTC)); got != want {
			t.Error(day, got)
		}
	}
}
