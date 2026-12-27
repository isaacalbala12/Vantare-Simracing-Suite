package studio

import (
	"encoding/json"
	"testing"

	"vantare/core/internal/jsonx"
)

type sender struct {
	*host
	sent []string
}

func (s *sender) Send(kind string, payload any) error {
	data, err := jsonx.Marshal(payload)
	s.sent = append(s.sent, kind+" "+string(data))
	return err
}

func TestPlaceMonitorIsTheCanvasMonitor(t *testing.T) {
	m, _ := studioAt(t, fixtureBytes)
	m.Monitors = twoMonitors
	s := &sender{host: newHost(pro)}
	ask := json.RawMessage(`{"kind":"studioMonitorRequest"}`)
	if err := m.Message(s, monitorKind, ask); err != nil {
		t.Fatal(err)
	}
	// Desenchufado el fijado, no se elige otro.
	m.Monitors = noMonitors
	if err := m.Message(s, monitorKind, ask); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`studioMonitor {"monitor":{"x":0.0,"y":0.0,"width":1920.0,"height":1080.0}}`,
		`studioMonitor {"monitor":null}`,
	}
	if len(s.sent) != 2 || s.sent[0] != want[0] || s.sent[1] != want[1] {
		t.Fatal(s.sent)
	}
	if err := m.Message(s, monitorKind, json.RawMessage(`{"kind":"studioMonitorRequest","x":1}`)); err == nil {
		t.Fatal("admite campos de más")
	}
}
