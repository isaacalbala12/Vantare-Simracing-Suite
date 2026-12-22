package runtimeservice

import (
	"slices"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services/outcome"
)

const (
	ahead  = uint64(outcome.RenewAheadAutoMs)
	urgent = uint64(outcome.RenewAheadUrgentMs)
)

var (
	start    = time.Unix(100_000, 0)
	verified = ipc.RenewalOutcomeVerified
	flaky    = ipc.RenewalOutcomeTransient
	denied   = ipc.RenewalOutcomeDefinitive
)

func basePolicy() ipc.Policy {
	return ipc.Policy{Version: ipc.ControlVersion, Revision: 1, CheckedAtMs: 1000,
		State: ipc.AccessState{Kind: ipc.AccessStateNoCredential}, Catalog: ipc.CatalogAccessFree}
}

func activePolicy() ipc.Policy {
	p := basePolicy()
	p.State.Kind = ipc.AccessStateActive
	return p
}

func until(ms uint64) *uint64 { return &ms }

func accountReply(session ipc.AccountSession) ipc.ServicesReply {
	return ipc.ServicesReply{Result: ipc.ServicesReplyAccount, AccountSession: session}
}

func signedIn() *renewal {
	r := &renewal{}
	reply := accountReply(ipc.AccountSessionSignedIn)
	r.observe(&reply)
	return r
}

func (r *renewal) try(p ipc.Policy, wall uint64, now time.Time) skip {
	return r.claim(p, wall, now, originAutomatic)
}

func want(t *testing.T, got, expected skip, context string) {
	t.Helper()
	if got != expected {
		t.Fatalf("%s: %q, quería %q", context, got, expected)
	}
}

func TestGrantsWithoutSignedDeadlineCheckAtStartupAndEachDay(t *testing.T) {
	for _, catalog := range []ipc.CatalogAccess{ipc.CatalogAccessFree, ipc.CatalogAccessFounders, ipc.CatalogAccessPro} {
		r, p := signedIn(), activePolicy()
		p.Catalog = catalog
		want(t, r.try(p, 1000, start), "", "arranque")
		want(t, r.try(p, 1000, start), skipBackoff, "repetido")
		// El día cuenta desde que termina una petición lenta.
		done := start.Add(2 * time.Minute)
		r.completed(verified, done)
		for day := uint64(1); day <= 3; day++ {
			end := done.Add(time.Duration(day) * 24 * time.Hour)
			p.CheckedAtMs = 1000 + day*86_400_000
			wall := p.CheckedAtMs
			for _, before := range []time.Duration{time.Minute, time.Millisecond} {
				want(t, r.try(p, wall, end.Add(-before)), skipNotDue, "antes")
			}
			want(t, r.try(p, wall, end), "", "al día")
			want(t, r.try(p, wall, end), skipBackoff, "suelo")
			r.completed(verified, end)
		}
	}
}

func TestTransientBackoffIsOneTwoFourEightFifteenMinutes(t *testing.T) {
	for _, catalog := range []ipc.CatalogAccess{ipc.CatalogAccessFree, ipc.CatalogAccessFounders} {
		r, p, now := signedIn(), activePolicy(), start
		p.Catalog = catalog
		want(t, r.try(p, 1000, now), "", "primero")
		for _, minutes := range []time.Duration{1, 2, 4, 8, 15, 15} {
			r.completed(flaky, now)
			reply := accountReply(ipc.AccountSessionSignedIn)
			r.observe(&reply) // observar de nuevo no repone el suelo
			end := now.Add(minutes * time.Minute)
			want(t, r.try(p, 1000, end.Add(-time.Millisecond)), skipBackoff, "suelo")
			want(t, r.try(p, 1000, end), "", "reintento")
			now = end
		}
		if catalog == ipc.CatalogAccessFounders {
			r.completed(verified, now)
			want(t, r.try(p, 1000, now.Add(1439*time.Minute)), skipNotDue, "diario")
			want(t, r.try(p, 1000, now.Add(24*time.Hour)), "", "diario")
		}
		r.completed(denied, now)
		want(t, r.try(p, 1000, now.Add(100*24*time.Hour)), skipBlocked, "definitivo")
	}
}

func TestDailyCheckWaitsForLiveExitAndKeepsGuards(t *testing.T) {
	r, p := &renewal{}, activePolicy()
	p.Live = true
	want(t, r.try(p, 1000, start), skipNoSession, "sin sesión")
	r = signedIn()
	want(t, r.try(p, 1000, start), skipLive, "en carrera")
	p.Live = false
	want(t, r.try(p, 1000, start), "", "fuera")
	r.completed(verified, start)
	day := start.Add(24 * time.Hour)
	p.Live = true
	want(t, r.try(p, 1000, day), skipLive, "en carrera")
	p.Live = false
	p.State = ipc.AccessState{Kind: ipc.AccessStateClockBehind, UntilMs: 1000}
	want(t, r.try(p, 1000, day), skipClockBehind, "reloj")
	p.State = ipc.AccessState{Kind: ipc.AccessStateActive}
	p.CheckedAtMs = 0
	want(t, r.try(p, 2000, day), skipStale, "política vieja")
	p.CheckedAtMs = 1000
	want(t, r.try(p, 1000, day), "", "vigente")
	r.completed(denied, day)
	want(t, r.try(p, 1000, day.Add(24*time.Hour)), skipBlocked, "rechazo")
}

func TestExplicitPurchaseReopensConfirmation(t *testing.T) {
	r, p := signedIn(), activePolicy()
	p.SignedUntilMs = until(3_601_000)
	r.lastAttempt = start
	r.completed(verified, start)
	m := func(n time.Duration) time.Time { return start.Add(n * time.Minute) }
	want(t, r.claim(p, 1000, m(1), originAutomatic), skipBackoff, "automático")
	r.userRecovery()
	want(t, r.claim(p, 1000, start.Add(59*time.Second), originPurchase), skipBackoff, "suelo")
	want(t, r.claim(p, 1000, m(1), originPurchase), "", "compra")
	for _, minute := range []time.Duration{2, 3, 4} {
		r.completed(verified, start)
		want(t, r.claim(p, 1000, m(minute), originPurchase), "", "ventana de compra")
	}
}

func TestFutureTombstoneSuppressesEveryOrigin(t *testing.T) {
	r, p := signedIn(), basePolicy()
	p.State = ipc.AccessState{Kind: ipc.AccessStateClockBehind, UntilMs: 10_000}
	for _, wall := range []uint64{1000, 5000, 10_000} {
		p.CheckedAtMs = wall
		for _, origin := range []renewalOrigin{originAutomatic, originPurchase} {
			want(t, r.claim(p, wall, start, origin), skipClockBehind, "lápida")
		}
	}
	if !r.lastAttempt.IsZero() {
		t.Fatal("no se reserva HTTP")
	}
	p.CheckedAtMs = 10_001
	want(t, r.try(p, 10_001, start), "", "pasada")
	// La frontera de pared, no la lápida adelantada del servidor.
	p.CheckedAtMs, p.State.UntilMs = 111_000, 110_000
	want(t, signedIn().try(p, 111_000, start), "", "pared")
}

func TestShortRecoveryKeepsFailuresAtZeroAndTheFloor(t *testing.T) {
	r, p, now := signedIn(), activePolicy(), start
	p.SignedUntilMs = until(3_601_000)
	for _, minute := range []uint64{0, 15, 30, 45} {
		wall := 1000 + minute*60_000
		p.CheckedAtMs = wall
		want(t, r.try(p, wall, now), "", "intento")
		r.completed(outcome.Reply(ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: p}).Renewal, now)
		if r.failures != 0 {
			t.Fatal(r.failures)
		}
		want(t, r.try(p, wall, now.Add(59*time.Second)), skipBackoff, "suelo")
		now = now.Add(15 * time.Minute)
	}
}

func TestSessionAloneControlsRenewalWithoutResettingBackoff(t *testing.T) {
	r, p := &renewal{}, basePolicy()
	message := "presentación"
	observe := func(session ipc.AccountSession) {
		reply := accountReply(session)
		reply.Error = &message // un error de presentación no cambia la sesión
		r.observe(&reply)
	}
	observe(ipc.AccountSessionSignedIn)
	want(t, r.try(p, 1000, start), "", "restaurada")
	r.completed(flaky, start)
	m := start.Add(time.Minute)
	for _, session := range []ipc.AccountSession{ipc.AccountSessionNeedsSignIn, ipc.AccountSessionPending, ipc.AccountSessionSignedOut} {
		observe(session)
		want(t, r.try(p, 1000, m), skipNoSession, string(session))
	}
	observe(ipc.AccountSessionSignedIn)
	want(t, r.try(p, 1000, start.Add(59*time.Second)), skipBackoff, "suelo")
	want(t, r.try(p, 1000, m), "", "tras el suelo")
}

func TestAutomaticRenewalStartsAtThirtySixHoursButARaceWaits(t *testing.T) {
	at := func(left uint64, live bool) ipc.Policy {
		p := activePolicy()
		p.Catalog, p.Live, p.SignedUntilMs = ipc.CatalogAccessPro, live, until(1000+left)
		return p
	}
	r := signedIn()
	want(t, r.try(at(ahead+1, false), 1000, start), skipNotDue, "con margen")
	for _, left := range []uint64{ahead, urgent + 1} {
		want(t, r.try(at(left, true), 1000, start), skipLive, "carrera")
	}
	if !r.lastAttempt.IsZero() {
		t.Fatal("sin red en carrera a 36 h")
	}
	want(t, r.try(at(ahead, false), 1000, start), "", "fuera de carrera")
	want(t, signedIn().try(at(urgent, true), 1000, start), "", "última hora")
	unsigned := at(0, false)
	unsigned.SignedUntilMs = nil
	daily := signedIn()
	daily.lastAttempt = start
	daily.completed(verified, start)
	want(t, daily.try(unsigned, 1000, start.Add(23*time.Hour)), skipNotDue, "sin fecha")
}

func TestUnchangedGrantPollsHourlyThenEveryFifteenMinutes(t *testing.T) {
	const first = uint64(10_000_000)
	r, p := signedIn(), activePolicy()
	p.Catalog, p.SignedUntilMs = ipc.CatalogAccessPro, until(first+ahead)
	var attempts []int
	for minute := 0; minute <= 2145; minute++ {
		wall := first + uint64(minute)*60_000
		p.CheckedAtMs = wall
		now := start.Add(time.Duration(minute) * time.Minute)
		if r.try(p, wall, now) == "" {
			attempts = append(attempts, minute)
			r.completed(verified, now)
		}
	}
	if len(attempts) != 39 || !slices.Equal(attempts[35:], []int{2100, 2115, 2130, 2145}) {
		t.Fatal(attempts)
	}
	for hour := range 35 {
		if attempts[hour] != hour*60 {
			t.Fatal(attempts[:35])
		}
	}
	// Un fallo dentro de la ventana sigue el reintento de 1 y 2 minutos.
	r, p.CheckedAtMs = signedIn(), first
	want(t, r.try(p, first, start), "", "primero")
	r.completed(verified, start)
	failed := start.Add(time.Hour)
	want(t, r.try(p, first, failed), "", "a la hora")
	r.completed(flaky, failed)
	want(t, r.try(p, first, failed.Add(59*time.Second)), skipBackoff, "1 min")
	want(t, r.try(p, first, failed.Add(time.Minute)), "", "1 min")
	r.completed(flaky, failed.Add(time.Minute))
	want(t, r.try(p, first, failed.Add(3*time.Minute-time.Millisecond)), skipBackoff, "2 min")
	want(t, r.try(p, first, failed.Add(3*time.Minute)), "", "2 min")
}

func TestExplicitRecoveryClearsARejectionButKeepsTheFloor(t *testing.T) {
	r, p := signedIn(), basePolicy()
	want(t, r.try(p, 1000, start), "", "primero")
	r.completed(denied, start)
	r.userRecovery()
	want(t, r.try(p, 1000, start.Add(59*time.Second)), skipBackoff, "suelo")
	want(t, r.try(p, 1000, start.Add(time.Minute)), "", "tras el suelo")
	r.completed(denied, start)
	r.lastAttempt = start.Add(2 * time.Minute)
	r.completed(flaky, start)
	want(t, r.try(p, 1000, start.Add(3*time.Minute)), "", "un fallo transitorio no bloquea")
}

func TestSignedDeadlinesLiveAndStaleBoundaries(t *testing.T) {
	r, p := signedIn(), activePolicy()
	p.Catalog, p.SignedUntilMs = ipc.CatalogAccessFounders, until(1000+ahead+1)
	m := func(n time.Duration) time.Time { return start.Add(n * time.Minute) }
	want(t, r.try(p, 1000, start), skipNotDue, "con fecha y margen no hay HTTP al arrancar")
	r.completed(verified, start)
	want(t, r.try(p, 1000, m(1)), skipNotDue, "")
	p.SignedUntilMs = until(1000 + 30*86_400_000)
	want(t, r.try(p, 1000, start.Add(24*time.Hour)), skipNotDue, "30 días")
	p.SignedUntilMs = until(1000 + ahead)
	want(t, r.try(p, 1000, m(1)), "", "36 h")
	p.Live, p.SignedUntilMs = true, until(1000+ahead*2+1)
	want(t, r.try(p, 1000, m(2)), skipLive, "carrera")
	p.Live, p.CheckedAtMs = false, 1001
	want(t, r.try(p, 1000, m(2)), skipStale, "futuro")
	r.lastCheck = start
	if r.shouldCheck(false, start.Add(29*time.Second)) || !r.shouldCheck(false, start.Add(30*time.Second)) {
		t.Fatal("cadencia de consulta")
	}
}

func TestCappedBackoffGetsThreeRetriesBeforeExpiry(t *testing.T) {
	const end = uint64(10_000_000)
	r, p := signedIn(), activePolicy()
	r.lastAttempt = start
	r.completed(verified, start)
	wall := end - urgent
	p.SignedUntilMs, p.CheckedAtMs = until(end), wall
	r.failures = 8
	var attempts []uint64
	for minute := uint64(0); minute <= 60; minute++ {
		at := wall + minute*60_000
		p.CheckedAtMs = at
		if r.try(p, at, start.Add(time.Duration(minute)*time.Minute)) == "" {
			attempts = append(attempts, minute)
			r.completed(flaky, start)
		}
	}
	if len(attempts) < 3 || !slices.Equal(attempts[:3], []uint64{15, 30, 45}) || attempts[len(attempts)-1] >= 60 {
		t.Fatal(attempts)
	}
}

func TestExpiredAndShortDeadlines(t *testing.T) {
	r, p := signedIn(), basePolicy()
	r.lastAttempt, r.failures, p.SignedUntilMs = start, 8, until(999)
	want(t, r.try(p, 1000, start.Add(time.Minute)), skipBackoff, "caducada: sin minuto eterno")
	want(t, r.try(p, 1000, start.Add(15*time.Minute)), "", "tope")

	r, p = signedIn(), activePolicy()
	r.lastAttempt, r.failures, p.SignedUntilMs = start, 8, until(241_000)
	want(t, r.try(p, 1000, start.Add(59*time.Second)), skipBackoff, "suelo de un minuto")
	want(t, r.try(p, 1000, start.Add(time.Minute)), "", "cerca del final")
	r.completed(verified, start)
	p.SignedUntilMs = until(1000 + ahead + 1)
	want(t, r.try(p, 1000, start.Add(2*time.Minute)), skipNotDue, "recuperada")
}
