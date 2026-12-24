package launcherresident

import (
	"encoding/json"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

type host struct {
	module.Host
	live, subscribed bool
	now              time.Time
	views            []View
	sent             map[string][]string
}

func (h *host) Status() module.CoreStatus { return module.CoreStatus{Live: h.live} }
func (h *host) Now() time.Time            { return h.now }
func (h *host) Subscribed(string) bool    { return h.subscribed }
func (h *host) AccountObservation() any   { return *observation() }
func (h *host) Emit(_ string, payload any) error {
	h.views = append(h.views, payload.(module.Value[View]).Value)
	return nil
}
func (h *host) Send(kind string, payload any) error {
	data, err := json.Marshal(payload)
	h.sent[kind] = append(h.sent[kind], string(data))
	return err
}

func TestModuleReviewFlowAndLiveSilence(t *testing.T) {
	f := asking(t, trusts...)
	m := New(f.path())
	h := &host{now: time.Now(), subscribed: true, sent: map[string][]string{}}
	request := func(method, params string) (any, error) { return m.Request(h, 1, method, json.RawMessage(params)) }
	target := marshal(t, f.reviewTarget())
	open := func() (string, error) {
		reply, err := request("launcher.resident.reviewOpen", `{"method":"x","target":`+target+`}`)
		if err != nil {
			return "", err
		}
		return reply.(module.Value[ticketReply]).Value.Ticket, nil
	}
	message := func(kind, body string) error { return m.Message(h, kind, json.RawMessage(body)) }

	must(t, m.Subscribe(h, topic))
	must(t, m.Tick(h))
	if len(h.views) != 1 {
		t.Fatal(len(h.views))
	}
	ticket, err := open()
	must(t, err)
	must(t, message("reviewContentRequest", `{"kind":"reviewContentRequest","ticket":"`+ticket+`"}`))
	must(t, message("reviewDecision", `{"kind":"reviewDecision","ticket":"`+ticket+`","decision":"cancel"}`))
	if len(h.sent["reviewContent"]) != 1 || len(h.sent["reviewFailure"]) != 0 || f.order().AnswerChecked == nil {
		t.Fatalf("%v", h.sent)
	}
	must(t, message("reviewDecision", `{"kind":"reviewDecision","ticket":"`+ticket+`","decision":"cancel"}`))
	if h.sent["reviewFailure"][0] != `{"reason":"unavailable"}` {
		t.Error(h.sent["reviewFailure"])
	}
	for _, bad := range []string{`{"kind":"reviewDecision","ticket":"a","decision":"maybe"}`,
		`{"kind":"reviewDecision","ticket":"a","decision":"cancel","message":"x"}`} {
		if message("reviewDecision", bad) == nil {
			t.Error("admite", bad)
		}
	}
	for _, bad := range []string{`{"method":"launcher.resident.get","path":"x"}`, `{"method":"launcher.resident.get","action":"trust"}`} {
		if _, err := request("launcher.resident.get", bad); err == nil {
			t.Error("admite", bad)
		}
	}
	if _, err := request("launcher.resident.answer", `{"method":"x","decision":"1","action":"trust"}`); err == nil {
		t.Error("respuesta sin destino")
	}

	ticket, err = open()
	must(t, err)
	h.live = true
	must(t, m.Tick(h))
	must(t, m.Subscribe(h, topic))
	if len(h.views) != 1 {
		t.Error("en pista no se observa")
	}
	_, err = open()
	is(t, err, module.ErrDenied)
	must(t, message("reviewContentRequest", `{"kind":"reviewContentRequest","ticket":"`+ticket+`"}`))
	must(t, message("reviewDecision", `{"kind":"reviewDecision","ticket":"`+ticket+`","decision":"cancel"}`))
	if len(h.sent["reviewFailure"]) != 3 || len(h.sent["reviewContent"]) != 1 {
		t.Errorf("%v", h.sent)
	}
	reply, err := request("launcher.resident.get", `{"method":"launcher.resident.get"}`)
	must(t, err)
	if view := reply.(module.Value[View]).Value; view.Online || view.Decision != nil {
		t.Error("en pista, vacío")
	}
	h.live = false
	if m.state.review.ticket != nil {
		t.Error("el ticket sobrevivió a la pista")
	}
	_, err = request("launcher.resident.answer", `{"method":"x","target":`+marshal(t, f.answerTarget(ipc.LauncherActionCancel))+`}`)
	is(t, err, module.ErrBusy) // la cancelación anterior sigue en el buzón
}
