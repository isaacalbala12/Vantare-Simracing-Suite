package strategy

// Porta lo de protocol/modules/strategy/dispatch_tests.rs que protege permisos,
// diálogos y cierre.

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
)

type reply struct {
	id      uint32
	method  string
	payload any
	err     error
}

// host es el anfitrión mínimo que usa el módulo.
type host struct {
	module.Host
	status  module.CoreStatus
	closing bool
	replies []reply
}

func (h *host) Status() module.CoreStatus { return h.status }
func (h *host) Now() time.Time            { return now }
func (h *host) Closing() bool             { return h.closing }
func (h *host) Reply(id uint32, method string, payload any, err error) error {
	h.replies = append(h.replies, reply{id, method, payload, err})
	return nil
}

func allowedHost() *host {
	account := "account-a"
	return &host{status: module.CoreStatus{AccountGeneration: &account,
		Access: module.AccessView{Verified: true, Strategy: true}}}
}

func request(m *Module, h *host, id uint32, body string) (any, error) {
	var head struct{ Method string }
	if err := json.Unmarshal([]byte(body), &head); err != nil {
		return nil, err
	}
	return m.Request(h, id, head.Method, json.RawMessage(body))
}

func TestAccessGatesEveryRequest(t *testing.T) {
	r := newRoot(t)
	m := New(diskFiles{}, r.dir)
	defer m.Close()
	h := allowedHost()
	for name, deny := range map[string]func(*host){
		"sin verificar":  func(h *host) { h.status.Access.Verified = false },
		"bloqueado":      func(h *host) { h.status.Access.Blocked = true },
		"sin estrategia": func(h *host) { h.status.Access.Strategy = false },
		"cerrando":       func(h *host) { h.closing = true },
	} {
		denied := allowedHost()
		deny(denied)
		for _, method := range m.Methods() {
			// El método se decide antes de leer lo demás.
			_, err := request(m, denied, 1, sample(method))
			if !errors.Is(err, module.ErrDenied) {
				t.Errorf("%s %s: %v", name, method, err)
			}
		}
	}
	if len(r.listing()) != 0 {
		t.Fatal("se escribió sin acceso")
	}
	payload, err := request(m, h, 1, `{"method":"strategy.open"}`)
	if err != nil || payload.(module.Value[view]).Value.State != stateEmpty {
		t.Fatal(payload, err)
	}
}

// sample es una petición bien formada de cada método.
func sample(method string) string {
	zeros := "0000000000000000000000000000000000000000000000000000000000000000"
	body := map[string]any{"method": method}
	with := func(pairs ...any) {
		for i := 0; i < len(pairs); i += 2 {
			body[pairs[i].(string)] = pairs[i+1]
		}
	}
	switch method {
	case "strategy.open", "strategy.view":
	case "strategy.cancel":
		with("computeId", 1)
	case "strategy.select":
		with("eventId", "a", "strategyId", "b", "revision", zeros)
	case "strategy.create":
		with("revision", zeros, "fields", eventFields())
	case "strategy.confirm":
		with("eventId", "a", "strategyId", "b", "revision", zeros, "fields", eventFields())
	case "strategy.compute":
		with("eventId", "a", "strategyId", "b", "revision", zeros, "form", eventForm())
	case "strategy.moveBoundary":
		with("revision", zeros, "computeId", 1, "index", 0, "lap", 1)
	case "strategy.moveStop":
		with("revision", zeros, "computeId", 1, "index", 0, "delta", 1)
	case "strategy.setStopService":
		with("revision", zeros, "computeId", 1, "index", 0, "fuelLiters", nil, "vePercent", 1.5, "changeTyres", true)
	case "strategy.useComparison":
		with("revision", zeros, "computeId", 1, "stops", 1)
	case "strategy.pickFile":
		with("revision", zeros, "mode", "open")
	case "strategy.export", "strategy.exportFile":
		with("revision", zeros, "target", map[string]any{"kind": "accepted"})
	case "strategy.save", "strategy.discard", "strategy.unaccept", "strategy.showAccepted":
		with("revision", zeros)
	default:
		with("revision", zeros, "computeId", 1)
	}
	data, err := marshal(body)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// Una petición mal formada no es un rechazo: cierra la sesión, como en Rust.
func TestMalformedRequestsAreNotFailures(t *testing.T) {
	m := New(diskFiles{}, newRoot(t).dir)
	defer m.Close()
	h := allowedHost()
	var failure *module.Error
	for _, method := range m.Methods() {
		for _, body := range []string{
			sample(method),
			sample(method)[:len(sample(method))-1] + `,"path":"C:/x"}`,
		}[1:] {
			if _, err := request(m, h, 1, body); err == nil || errors.As(err, &failure) {
				t.Error(method, err)
			}
		}
		if _, err := request(m, h, 1, sample(method)); err != nil && !errors.As(err, &failure) {
			t.Error(method, "la muestra no se lee:", err)
		}
	}
	for _, body := range []string{
		`{"method":"strategy.setStopService","revision":"a","computeId":1,"index":0,"fuelLiters":null,"vePercent":null}`,
		`{"method":"strategy.setStopService","revision":"a","computeId":1,"index":0,"fuelLiters":"7","vePercent":null,"changeTyres":null}`,
		`{"method":"strategy.setStopService","revision":"a","computeId":1,"index":0,"fuelLiters":null,"vePercent":null,"changeTyres":1}`,
		`{"method":"strategy.moveStop","revision":"a","computeId":1,"index":0,"delta":200}`,
		`{"method":"strategy.cancel","computeId":-1}`,
		`{"method":"strategy.pickFile","revision":"a","mode":"delete"}`,
		`{"method":"strategy.create","revision":"a","fields":{"name":"x"}}`,
		`{"method":"strategy.select","eventId":"a","strategyId":"b"}`,
	} {
		if _, err := request(m, h, 1, body); err == nil || errors.As(err, &failure) {
			t.Error(body, err)
		}
	}
}

func message(m *Module, h *host, body string) error {
	return m.Message(h, pickedKind, json.RawMessage(body))
}

func TestPickedStrategyFile(t *testing.T) {
	r := newRoot(t)
	m := New(diskFiles{}, r.dir)
	defer m.Close()
	h := allowedHost()
	for _, body := range []string{
		`{"kind":"pickedStrategyFile","id":1}`, `{"kind":"pickedStrategyFile","path":null}`,
		`{"kind":"pickedStrategyFile","id":1,"path":null,"command":"x"}`,
	} {
		if message(m, h, body) == nil {
			t.Error("aceptado", body)
		}
	}
	last := func() reply { return h.replies[len(h.replies)-1] }
	answer := `{"kind":"pickedStrategyFile","id":2147483655,"path":null}`
	if err := message(m, h, answer); err != nil || !errors.Is(last().err, module.ErrDenied) || last().id != pickID {
		t.Fatal(last())
	}
	open := must[any](t)(request(m, h, 1, `{"method":"strategy.open"}`)).(module.Value[view]).Value
	ask := `{"method":"strategy.pickFile","mode":"open","revision":"` + open.Revision + `"}`
	_, err := request(m, h, 1, ask)
	wantError(t, err, module.ErrDenied)
	must[any](t)(request(m, h, pickID, ask))
	if err := message(m, h, answer); err != nil || last().err != nil || last().method != "strategy.pickFile" {
		t.Fatal(last())
	}
	// Sin acceso se deniega y el ticket se pierde.
	must[any](t)(request(m, h, pickID, ask))
	denied := allowedHost()
	denied.status.Access.Blocked = true
	if err := message(m, denied, answer); err != nil || !errors.Is(denied.replies[0].err, module.ErrDenied) {
		t.Fatal(denied.replies)
	}
	if err := message(m, h, answer); err != nil || !errors.Is(last().err, module.ErrDenied) {
		t.Fatal(last())
	}
}

func TestExportRepliesWithItsOwnMethod(t *testing.T) {
	r := newRoot(t)
	m := New(diskFiles{}, r.dir)
	defer m.Close()
	h := allowedHost()
	h.status.AccountGeneration = nil
	s, v := planned(t, r)
	m.state = s
	body := `{"method":"strategy.exportFile","revision":"` + v.Revision + `","target":{"kind":"proposal","computeId":1}}`
	ack := must[any](t)(request(m, h, pickID, body)).(module.Value[exportFile])
	if ack.Value.Kind != "ticket" {
		t.Fatal(ack)
	}
	answer, err := marshal(map[string]any{"kind": pickedKind, "id": uint32(pickID), "path": r.file("plan.csv")})
	if err != nil {
		t.Fatal(err)
	}
	if err := message(m, h, string(answer)); err != nil {
		t.Fatal(err)
	}
	got := h.replies[0]
	if got.err != nil || got.method != "strategy.exportFile" || got.payload.(module.Value[exportFile]).Value.Kind != "saved" {
		t.Fatalf("%+v", got)
	}
}

// El cálculo se recoge en la vuelta de la sesión; un cierre pendiente no suelta
// nada y Close suelta el borrador sin dejar trabajo vivo.
func TestTickClosingAndClose(t *testing.T) {
	r := newRoot(t)
	m := New(diskFiles{}, r.dir)
	h := allowedHost()
	h.status.AccountGeneration = nil
	m.state = created(t, r)
	event, variantID, revision := activeParams(m.state)
	must[view](t)(m.state.compute(&computeParams{event, variantID, revision, eventForm()}))
	for deadline := time.Now().Add(30 * time.Second); m.state.calc.running(); time.Sleep(time.Millisecond) {
		if err := m.Tick(h); err != nil || time.Now().After(deadline) {
			t.Fatal("el cálculo no acaba", err)
		}
	}
	if m.state.view().Plan.State != planCalculated {
		t.Fatal(m.state.view().Plan.State)
	}
	must[view](t)(m.state.compute(&computeParams{event, variantID, m.state.revision, eventForm()}))
	h.closing = true
	if err := m.Tick(h); err != nil || !m.state.opened || m.state.doc == nil {
		t.Fatal("un cierre pendiente soltó el borrador")
	}
	if err := m.Close(); err != nil || m.state.calc.running() || m.state.doc != nil {
		t.Fatal("quedó trabajo vivo")
	}
}
