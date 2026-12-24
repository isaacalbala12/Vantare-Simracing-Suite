package module

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

type counter struct{ total int }

type addParams struct {
	By int `json:"by"`
}

func (p *addParams) Check() error {
	if p.By < 0 {
		return errors.New("negativo")
	}
	return nil
}

var counterOrders = Orders[*counter]{
	"counter.get": Plain(func(s *counter, _ Call) (any, error) { return Reply(s.total, nil) }),
	"counter.add": On(func(s *counter, c Call, p *addParams) (any, error) {
		if c.ID != 7 || c.Method != "counter.add" {
			return nil, ErrDenied
		}
		s.total += p.By
		return Reply(s.total, nil)
	}),
}

func TestOrdersAnswerByName(t *testing.T) {
	if got := counterOrders.Methods(); !slices.Equal(got, []string{"counter.add", "counter.get"}) {
		t.Fatal(got)
	}
	s := &counter{}
	for _, body := range []string{`{"method":"counter.add","by":2}`, `{"method":"counter.get"}`} {
		var head struct{ Method string }
		if err := json.Unmarshal([]byte(body), &head); err != nil {
			t.Fatal(err)
		}
		payload, err := counterOrders.Request(s, nil, 7, head.Method, []byte(body))
		if err != nil || payload != (Value[int]{2}) {
			t.Fatal(head.Method, payload, err)
		}
	}
}

// Un *Error se contesta; cualquier otro cierra la sesión.
func TestMalformedOrderClosesTheSession(t *testing.T) {
	s := &counter{}
	for method, bodies := range map[string][]string{
		"counter.add": {`{"method":"counter.add"}`, `{"method":"counter.add","by":"2"}`, `{"method":"counter.add","by":2,"x":1}`,
			`{"method":"counter.add","by":2,"by":2}`, `{"method":"counter.add","by":null}`,
			`{"method":"counter.add","by":-1}`, `[]`, `{`},
		"counter.get":  {`{"method":"counter.get","by":2}`},
		"counter.none": {`{"method":"counter.none"}`},
	} {
		for _, body := range bodies {
			run, err := counterOrders.Read(method, []byte(body))
			var answered *Error
			if err == nil || run != nil || errors.As(err, &answered) || errors.Is(err, ErrLater) {
				t.Error(body, err)
			}
		}
	}
	if s.total != 0 {
		t.Error(s.total)
	}
}

// Leer no hace nada: el permiso se mira antes de atender.
func TestReadLeavesRoomForThePermission(t *testing.T) {
	s := &counter{}
	run, err := counterOrders.Read("counter.add", []byte(`{"method":"counter.add","by":3}`))
	if err != nil || s.total != 0 {
		t.Fatal(s.total, err)
	}
	if _, err := run(s, Call{ID: 7, Method: "counter.add"}); err != nil || s.total != 3 {
		t.Fatal(s.total, err)
	}
}

func TestReplyKeepsTheFailure(t *testing.T) {
	if payload, err := Reply(1, ErrBusy); payload != nil || err != ErrBusy {
		t.Fatal(payload, err)
	}
}

func TestNotedOnlyMarksFailures(t *testing.T) {
	plain := errors.New("rota")
	if err := Noted("settings", plain); err != plain {
		t.Error(err)
	}
	if err := Noted("settings", nil); err != nil {
		t.Error(err)
	}
	failure, ok := Noted("settings", ErrBusy).(*Error)
	if !ok || failure.Section != "settings" || !errors.Is(failure, ErrBusy) || ErrBusy.Section != "" {
		t.Error(failure)
	}
}
