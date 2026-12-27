package launcherresident

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	engine "vantare/core/internal/launcher"
)

func TestQuestionProjectionIsClosed(t *testing.T) {
	for action, kind := range map[ipc.LauncherAction]string{
		"trust": "authorization", "reuse": "alreadyRunning", "restart": "alreadyRunning", "stop": "failure",
		"continue": "failure", "leave": "closing", "close-started": "closing", "cancel": "generic",
	} {
		q := projectQuestion(&ipc.Decision{ID: ^uint64(0), Message: `C:\Users\private\game.exe`, Actions: []ipc.LauncherAction{action}})
		if q == nil || q.Kind != kind || q.ID != "18446744073709551615" || q.Actions[0].Label == "" || strings.Contains(marshal(t, q), "private") {
			t.Errorf("%s: %+v", action, q)
		}
	}
	for _, actions := range [][]ipc.LauncherAction{nil, {"cancel", "cancel"}, slices.Repeat([]ipc.LauncherAction{"cancel"}, 9)} {
		if projectQuestion(&ipc.Decision{ID: 1, Actions: actions}) != nil {
			t.Error("proyecta", actions)
		}
	}
}

// idleState observa un documento sin capacidades.
func idleState(t *testing.T, change func(*engine.Document)) *fixture {
	f := newFixture(t, ipc.CapabilityTypedTerminal)
	if change != nil {
		change(&f.doc)
		f.writeDocument()
	}
	return f
}

func TestReadsNeverCreateOrChangeTheDocument(t *testing.T) {
	f := idleState(t, nil)
	must(t, os.Remove(f.path()))
	if f.s.view(nil, time.Now()).Protected {
		t.Error("ausente no es protegido")
	}
	if _, err := os.Stat(f.path()); err == nil {
		t.Error("creado")
	}
	for _, data := range []string{"{", `{"version":999}`} {
		must(t, os.WriteFile(f.path(), []byte(data), 0o600))
		if !f.s.view(nil, time.Now()).Protected {
			t.Error("protegido")
		}
		if got, _ := os.ReadFile(f.path()); string(got) != data {
			t.Error("cambiado")
		}
		f.noOrder()
	}
	for _, path := range []string{`\\server\share\launcher.json`, `\\?\UNC\server\share\launcher.json`, `\\.\pipe\launcher.json`} {
		s := &state{path: path, wall: f.s.wall}
		if view := s.view(nil, time.Now()); !view.Protected || s.document.seen {
			t.Error(path)
		}
	}
}

func TestFreshnessRegistrationAndPollingNeverWrite(t *testing.T) {
	f := idleState(t, func(d *engine.Document) { d.Profiles[0].Hotkey = "ctrl+shift+1" })
	message := `C:\Users\private\game.exe --private`
	f.status.Running, f.status.Progress, f.status.Error = true, message, &message
	f.status.Decision = &ipc.Decision{ID: 3, Message: message, Actions: trusts}
	f.status.Profiles = []ipc.Registration{{Profile: "qa", Hotkey: "ctrl+shift+1", Registered: true}}
	f.publish()
	before, _ := os.ReadFile(f.path())
	now := time.Now()
	first := f.s.observe(nil, now)
	if !first.Online || !first.Running || !first.Error || first.Registrations[0].State != "registered" {
		t.Errorf("%s", marshal(t, first))
	}
	if text := marshal(t, first); strings.Contains(text, "Users") || strings.Contains(text, "private") {
		t.Error("fuga", text)
	}
	if f.s.changed(nil, now.Add(500*time.Millisecond)) != nil {
		t.Error("sin cambios")
	}
	f.status.UpdatedMs = 1
	f.publish()
	if f.s.changed(nil, now.Add(999*time.Millisecond)) != nil {
		t.Error("antes de tiempo")
	}
	expired := f.s.changed(nil, now.Add(time.Second))
	if expired == nil || expired.Online || expired.Running || expired.Error || expired.Decision != nil ||
		expired.Execution != nil || expired.Registrations[0].State != "unconfirmed" {
		t.Fatalf("%+v", expired)
	}
	f.s.reset()
	if f.s.changed(nil, now.Add(time.Second)) == nil {
		t.Error("tras reiniciar")
	}
	if after, _ := os.ReadFile(f.path()); string(after) != string(before) {
		t.Error("cambiado")
	}
	f.noOrder()
}

func TestInvalidStatusesAreOffline(t *testing.T) {
	f := idleState(t, func(d *engine.Document) { d.Profiles[0].Hotkey = "ctrl+1" })
	f.status.Decision = &ipc.Decision{ID: 1, Actions: trusts}
	now := uint64(time.Now().UnixMilli())
	f.status.UpdatedMs = now
	good := marshal(t, f.status)
	for name, data := range map[string]string{
		"acción ajena": strings.Replace(good, `"trust"`, `"execute"`, 1),
		"versión":      strings.Replace(good, `"version":2`, `"version":3`, 1),
		"del futuro":   strings.Replace(good, `"updated_ms":`, `"updated_ms":9`, 1),
		"enorme":       strings.Replace(good, `"progress":""`, `"progress":"`+strings.Repeat("x", 128<<10)+`"`, 1),
	} {
		if data == good {
			t.Fatal("sin cambio", name)
		}
		must(t, os.WriteFile(ipc.LauncherStatusPath(f.path()), []byte(data), 0o600))
		view := f.s.view(nil, time.Now())
		if view.Online || view.Decision != nil || view.Registrations[0].State != "unconfirmed" {
			t.Error(name)
		}
	}
}

func TestDocumentProjectionIsReusedUntilItChanges(t *testing.T) {
	f := idleState(t, func(d *engine.Document) { d.Profiles[0].Hotkey, d.Profiles[0].Name = "ctrl+1", "Creator" })
	name := func() string { return f.s.view(nil, time.Now()).Registrations[0].Name }
	first := name()
	info, err := os.Stat(f.path())
	must(t, err)
	f.doc.Profiles[0].Name = "Changed"
	f.writeDocument()
	must(t, os.Chtimes(f.path(), info.ModTime(), info.ModTime()))
	if name() != first {
		t.Error("se releyó con la misma fecha y tamaño")
	}
	f.doc.Profiles[0].Name = "A much longer name"
	f.writeDocument()
	if name() != f.doc.Profiles[0].Name {
		t.Error("no se releyó")
	}
}

func TestOversizedProjectionIsProtected(t *testing.T) {
	f := idleState(t, func(d *engine.Document) { d.Profiles[0].Hotkey = strings.Repeat("q", 2<<20) })
	view := f.s.view(nil, time.Now())
	if !view.Protected || len(view.Registrations) != 0 {
		t.Fatal("sin proteger")
	}
	message, err := module.Response(^uint32(0), "launcher.resident.get", module.ValueOf(view))
	must(t, err)
	if len(message) >= hubhost.Limit {
		t.Error(len(message))
	}
}

func TestExecutionProjection(t *testing.T) {
	f := newFixture(t, ipc.CapabilityRevisionCheckedLaunch)
	f.record(ipc.EventKind{Kind: ipc.EventKindReceived, Request: ipc.RequestID(strings.Repeat("b", 32)),
		ReceivedReceipt: ipc.LaunchReceipt{Kind: ipc.LaunchReceiptAccepted, Run: 1}})
	f.record(ipc.EventKind{Kind: ipc.EventKindFinished, Run: 1, FinishedOutcome: ipc.ChainOutcome{Kind: ipc.ChainOutcomeFailed, Reason: ipc.ChainFailureStepFailed}})
	f.publish()
	now := time.Now()
	first := f.s.changed(nil, now)
	if first == nil || len(first.Execution.Events) != 2 || first.Execution.Results.Kind != "unsupported" || !first.Execution.RevisionCheckedLaunch {
		t.Fatalf("%+v", first)
	}
	want := `{"seq":"2","kind":{"kind":"finished","run":"1","outcome":{"kind":"failed","reason":"step-failed"}}}`
	if got := marshal(t, first.Execution.Events[1]); got != want {
		t.Error(got)
	}
	f.publish()
	if f.s.changed(nil, now.Add(checkEvery)) != nil {
		t.Error("la marca de tiempo no es un cambio")
	}
	// Un residente reiniciado no conserva recibos.
	f.ext().Instance, f.ext().Events = ipc.ResidentInstance(other), []ipc.ExecutionEvent{}
	f.publish()
	restarted := f.s.changed(nil, now.Add(2*checkEvery))
	if restarted == nil || restarted.Execution.Instance == first.Execution.Instance || len(restarted.Execution.Events) != 0 {
		t.Fatalf("%+v", restarted)
	}
	f.ext().Capabilities = []ipc.Capability{ipc.CapabilityStepResultsRetry}
	f.publish()
	if got := f.s.view(nil, now).Execution.Results; got.Kind != "unknown" {
		t.Error(got.Kind)
	}
	r, _ := retryFixture(t)
	if got := r.s.view(nil, now).Execution.Results; got.Kind != "known" || got.Value.Run != 1 || string(got.Value.AccountGeneration) != accountID {
		t.Errorf("%+v", got)
	}
}

func TestReviewIsOfferedOnlyWithScopeAndPermission(t *testing.T) {
	f := asking(t, trusts...)
	view := f.s.view(observation(), time.Now())
	if view.Decision.Review != reviewAvailable {
		t.Fatal(view.Decision.Review)
	}
	for _, secret := range []string{"QA/private.exe", "--private"} {
		if strings.Contains(marshal(t, view), secret) {
			t.Error("fuga")
		}
	}
	for _, account := range []*ipc.AccountObservation{nil, revoked()} {
		if f.s.view(account, time.Now()).Decision.Review != reviewUnavailable {
			t.Error("sin permiso no se mira")
		}
	}
	for _, message := range []string{"", "bad\x00message"} {
		f.status.Decision.Message = message
		f.publish()
		if f.s.view(observation(), time.Now()).Decision.Review != reviewUnavailable {
			t.Error(message)
		}
	}
	f.status.Decision.Message = reviewMessage(strings.Repeat("a", 201), "QA/private.exe")
	f.publish()
	if f.s.view(observation(), time.Now()).Decision.Review != reviewTooLong {
		t.Error("demasiado largo")
	}
	_, err := f.s.openReview(observation(), f.reviewTarget())
	is(t, err, rejectedAnswer("unavailable"))
}

func (f *fixture) opened(now time.Time) string {
	f.t.Helper()
	reply, err := f.s.openReview(observation(), f.reviewTarget())
	must(f.t, err)
	if _, failure := f.s.content(observation(), reply.Ticket, now); failure != "" {
		f.t.Fatal(failure)
	}
	return reply.Ticket
}

func issued() *uint64 { now := uint64(time.Now().UnixMilli()); return &now }

func TestTicketIsSingleUseAndTrustCarriesTheDigest(t *testing.T) {
	f := asking(t, trusts...)
	old, err := f.s.openReview(observation(), f.reviewTarget())
	must(t, err)
	reply, err := f.s.openReview(observation(), f.reviewTarget())
	must(t, err)
	now := time.Now()
	if reply.Ticket == old.Ticket || len(reply.Ticket) != 32 || strings.Trim(reply.Ticket, "0123456789abcdef") != "" {
		t.Fatal(reply.Ticket)
	}
	if _, failure := f.s.content(observation(), old.Ticket, now); failure != failureUnavailable {
		t.Error(failure)
	}
	// Sin haber visto el contenido no hay confianza.
	if failure := f.s.decide(observation(), &reviewDecision{reply.Ticket, chooseTrust, issued()}, now); failure != failureUnavailable {
		t.Error(failure)
	}
	f.noOrder()
	ticket := f.opened(now)
	content, failure := f.s.content(observation(), ticket, now)
	want, err := ipc.ReviewPages(f.status.Decision.Message)
	must(t, err)
	if failure != "" || !slices.Equal(content.Pages, want) {
		t.Fatal(failure)
	}
	input := &reviewDecision{ticket, chooseTrust, issued()}
	if failure := f.s.decide(observation(), input, now); failure != "" {
		t.Fatal(failure)
	}
	order := f.order().AnswerChecked
	if order.Action != "trust" || order.Review.PagesDigest != digest(content.Pages) || order.Review.IssuedMs != *input.IssuedMs {
		t.Errorf("%+v", order)
	}
	must(t, os.Remove(ipc.LauncherRequestPath(f.path())))
	if f.s.decide(observation(), input, now) != failureUnavailable {
		t.Error("reutilizado")
	}
	f.noOrder()
	// El resultado llega con el recibo del residente.
	f.ext().Question, f.status.Decision = nil, nil
	f.record(ipc.EventKind{Kind: ipc.EventKindOrderReceived, Request: order.Request,
		OrderReceivedReceipt: ipc.OrderReceipt{Kind: ipc.OrderReceiptAccepted, Run: 1}})
	f.publish()
	view := f.s.view(observation(), now)
	if view.ReviewOutcome == nil || *view.ReviewOutcome != (reviewOutcome{bigID, stateTrusted}) {
		t.Fatalf("%+v", view.ReviewOutcome)
	}
	// Otra pregunta retira el resultado.
	f.status.Decision = &ipc.Decision{ID: 9007199254740994, Message: reviewMessage("--replacement", "QA/private.exe"), Actions: trusts}
	f.publish()
	if f.s.view(observation(), now).ReviewOutcome != nil {
		t.Error("resultado de otra pregunta")
	}
}

func TestOutcomeStates(t *testing.T) {
	now := time.Now()
	queued := &outcome{target: ReviewTarget{Run: "1"}, request: "mine", choice: chooseCancel, submitted: now}
	execution := func(receipt ipc.OrderReceipt, request ipc.RequestID) *ipc.ExecutionStatus {
		return &ipc.ExecutionStatus{Events: []ipc.ExecutionEvent{{Seq: 1, Kind: ipc.EventKind{Kind: ipc.EventKindOrderReceived,
			Request: request, OrderReceivedReceipt: receipt}}}}
	}
	rejected := func(r ipc.OrderRejection) ipc.OrderReceipt {
		return ipc.OrderReceipt{Kind: ipc.OrderReceiptRejected, Reason: r}
	}
	for want, receipt := range map[string]ipc.OrderReceipt{
		stateDeclined: {Kind: ipc.OrderReceiptAccepted, Run: 1},
		"changed":     rejected(ipc.OrderRejectionWrongInstance),
		"unavailable": rejected(ipc.OrderRejectionDenied),
	} {
		if got := queued.state(execution(receipt, "mine"), now); got != want {
			t.Error(want, got)
		}
	}
	if queued.state(execution(ipc.OrderReceipt{Kind: ipc.OrderReceiptAccepted, Run: 2}, "mine"), now) != "unavailable" {
		t.Error("otra cadena")
	}
	other := execution(ipc.OrderReceipt{Kind: ipc.OrderReceiptAccepted, Run: 1}, "theirs")
	if queued.state(other, now.Add(receiptTimeout-time.Millisecond)) != "" || queued.state(other, now.Add(receiptTimeout)) != "unavailable" {
		t.Error("plazo del recibo")
	}
}

func TestChangedOrExpiredTicketsNeverCreateOrders(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*fixture, *ipc.AccountObservation)
		after  time.Duration
		want   reviewFailure
	}{
		"contenido": {func(f *fixture, _ *ipc.AccountObservation) {
			f.status.Decision.Message = reviewMessage("--changed", "QA/private.exe")
		}, 0, failureChanged},
		"caducado": {func(*fixture, *ipc.AccountObservation) {}, ticketLifetime, failureExpired},
		"otra pregunta": {func(f *fixture, _ *ipc.AccountObservation) {
			f.status.Decision.ID++
			f.ext().Question.Decision = "9007199254740994"
		}, 0, failureChanged},
		"otra cuenta":   {func(_ *fixture, o *ipc.AccountObservation) { o.Generation = ipc.AccountGeneration(other) }, 0, failureChanged},
		"otra revisión": {func(f *fixture, _ *ipc.AccountObservation) { f.ext().Question.Revision = other }, 0, failureChanged},
		"otra cadena": {func(f *fixture, _ *ipc.AccountObservation) {
			f.record(ipc.EventKind{Kind: ipc.EventKindStarted, Run: 2})
			f.ext().Question.Run = 2
		}, 0, failureChanged},
		"ruta disfrazada": {func(f *fixture, _ *ipc.AccountObservation) {
			f.status.Decision.Message = reviewMessage("--private", "QA/private\u2024exe")
		}, 0, failureUnavailable},
		"ruta rara": {func(f *fixture, _ *ipc.AccountObservation) {
			f.status.Decision.Message = reviewMessage("--private", "QA/private.appref-ms")
		}, 0, failureUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			f := asking(t, trusts...)
			now := time.Now()
			ticket := f.opened(now)
			current := observation()
			c.change(f, current)
			f.publish()
			at := now.Add(c.after)
			if _, failure := f.s.content(current, ticket, at); failure != c.want {
				t.Error("contenido", failure)
			}
			input := &reviewDecision{ticket, chooseTrust, issued()}
			if failure := f.s.decide(current, input, at); failure != c.want {
				t.Error("decisión", failure)
			}
			if f.s.decide(current, input, at) != failureUnavailable {
				t.Error("reutilizado")
			}
			f.noOrder()
		})
	}
}

func TestOpeningChecksScopeAndCancelNeedsNoProof(t *testing.T) {
	f := asking(t, trusts...)
	for reason, change := range map[ipc.AnswerRejection]func(*ReviewTarget){
		"wrong-instance":    func(r *ReviewTarget) { r.Instance = other },
		"account-changed":   func(r *ReviewTarget) { r.AccountGeneration = other },
		"wrong-run":         func(r *ReviewTarget) { r.Run = "999" },
		"revision-mismatch": func(r *ReviewTarget) { r.Revision = other },
		"stale-question":    func(r *ReviewTarget) { r.Decision = "999" },
	} {
		target := f.reviewTarget()
		change(&target)
		_, err := f.s.openReview(observation(), target)
		is(t, err, rejectedAnswer(reason))
	}
	_, err := f.s.openReview(revoked(), f.reviewTarget())
	is(t, err, rejectedAnswer("denied"))
	_, err = f.s.openReview(nil, f.reviewTarget())
	is(t, err, module.ErrCoreUnavailable)
	now := time.Now()
	ticket := f.opened(now)
	// Cancelar con hora de autorización no es una cancelación.
	if f.s.decide(observation(), &reviewDecision{ticket, chooseCancel, issued()}, now) != failureUnavailable {
		t.Error("cancelar con prueba")
	}
	ticket = f.opened(now)
	if failure := f.s.decide(observation(), &reviewDecision{Ticket: ticket, Decision: chooseCancel}, now); failure != "" {
		t.Fatal(failure)
	}
	if order := f.order().AnswerChecked; order.Action != "cancel" || order.Review != nil {
		t.Errorf("%+v", order)
	}
}

func TestOldOrMissingConfirmationIsRejected(t *testing.T) {
	now := time.Now()
	old := uint64(now.UnixMilli()) - ipc.AuthorizationMS - 1
	for want, issuedMs := range map[reviewFailure]*uint64{failureExpired: &old, failureUnavailable: nil} {
		f := asking(t, trusts...)
		ticket := f.opened(now)
		if got := f.s.decide(observation(), &reviewDecision{ticket, chooseTrust, issuedMs}, now); got != want {
			t.Error(want, got)
		}
		f.noOrder()
	}
}

func TestOpenReviewWithoutDecisionExpires(t *testing.T) {
	f := asking(t, trusts...)
	now := time.Now()
	opened := now.Add(45 * time.Second)
	reply, err := f.s.openReview(observation(), f.reviewTarget())
	must(t, err)
	if _, failure := f.s.content(observation(), reply.Ticket, opened); failure != "" {
		t.Fatal(failure)
	}
	if f.s.observe(observation(), opened.Add(ticketLifetime-time.Second)).ReviewOutcome != nil {
		t.Error("antes del plazo")
	}
	view := f.s.changed(observation(), opened.Add(ticketLifetime))
	if view == nil || view.ReviewOutcome == nil || view.ReviewOutcome.State != "expired" {
		t.Fatal("sin caducar")
	}
	if _, failure := f.s.content(observation(), reply.Ticket, opened.Add(ticketLifetime)); failure != failureUnavailable {
		t.Error(failure)
	}
	f.noOrder()
}

func TestDisguisedPathsCannotBeTrusted(t *testing.T) {
	lookalike, unusual := reviewBlockedLookalike, reviewBlockedUnusualPath
	for path, want := range map[string]reviewState{
		"QA/private.\u0435\u0445\u0435": lookalike, "QA/private\u2024exe": lookalike, "QA/private.exe::$DATA": unusual,
		"QA/private.\u0435\u0445\u0435 ": lookalike, "QA/private.\ua4f0\ua4eb\ua4f0": lookalike, "QA/private.exe\u200b": unusual,
		"QA/private\u00b7exe": lookalike, "QA/private\u30fbexe": lookalike, "QA/private\u0323exe": unusual,
		"QA/private.appref-ms": unusual, "QA/private": unusual,
	} {
		f := asking(t, trusts...)
		f.status.Decision.Message = reviewMessage("--private", path)
		f.publish()
		view := f.s.view(observation(), time.Now())
		if view.Decision.Review != want || strings.Contains(marshal(t, view), "QA/private") {
			t.Errorf("%q: %s", path, view.Decision.Review)
		}
		_, err := f.s.openReview(observation(), f.reviewTarget())
		is(t, err, rejectedAnswer("unavailable"))
		f.noOrder()
	}
}

// Un paso bloqueado decide aunque otro anterior falle por otra cosa (#2903).
func TestABlockAfterAFailingStepWins(t *testing.T) {
	for name, change := range map[string]func(map[string]any){
		"sin ruta":   func(s map[string]any) { s["path"] = "" },
		"ruta larga": func(s map[string]any) { s["path"] = strings.Repeat("x", 261) },
		"argumento":  func(s map[string]any) { s["args"] = []string{strings.Repeat("a", 201)} },
		"no cabe":    func(s map[string]any) { s["args"] = []string{strings.Repeat("a", 70_000)} },
	} {
		for path, want := range map[string]reviewState{"QA/private\u2024exe": reviewBlockedLookalike, "QA/private.appref-ms": reviewBlockedUnusualPath} {
			f := asking(t, trusts...)
			now := time.Now()
			_, err := f.s.openReview(observation(), f.reviewTarget())
			must(t, err)
			var message map[string]any
			must(t, json.Unmarshal([]byte(reviewMessage("--private", "QA/private.exe")), &message))
			steps := message["steps"].([]any)
			first := steps[0].(map[string]any)
			later := map[string]any{}
			for k, v := range first {
				later[k] = v
			}
			later["path"] = path
			change(first)
			message["steps"] = append(steps, later)
			data, err := json.Marshal(message)
			must(t, err)
			f.status.Decision.Message = string(data)
			f.publish()
			view := f.s.view(observation(), now)
			if view.Decision.Review != want || view.ReviewOutcome == nil || view.ReviewOutcome.State != "changed" {
				t.Errorf("%s %q: %+v %+v", name, path, view.Decision.Review, view.ReviewOutcome)
			}
			_, err = f.s.openReview(observation(), f.reviewTarget())
			is(t, err, rejectedAnswer("unavailable"))
			f.noOrder()
		}
	}
}
