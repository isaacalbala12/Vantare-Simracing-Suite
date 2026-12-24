package triage

import (
	"encoding/json"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
	center "vantare/core/internal/hubhost/testing"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

var hex64 = strings.Repeat("a", 64)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "triage") {
		var target any
		switch {
		case m.Where == "failure":
			continue
		case m.Where == "request" && m.Name == "triage.prepare":
			target = &prepareParams{}
		case m.Where == "request":
			target = &sendParams{}
		case m.Name == "triage.prepare":
			target = &module.Value[Preview]{}
		case m.Name == "triage.send":
			target = &module.Value[center.View]{}
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
			continue
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, target)
	}
}

type host struct {
	module.Host
	access module.AccessView
}

func (h host) Status() module.CoreStatus { return module.CoreStatus{Access: h.access} }

var tester = module.AccessView{Verified: true, Tester: true}

func ask(access module.AccessView, params string) (*module.Remote, error) {
	var head struct{ Method string }
	_ = json.Unmarshal([]byte(params), &head)
	payload, err := Module{}.Request(host{access: access}, 1, head.Method, []byte(params))
	r, _ := payload.(*module.Remote)
	return r, err
}

const prepareAll = `{"method":"triage.prepare","selection":{"items":["posthog_session","system","session","app_log","telemetry_fragment"]},"consent":true}`

func TestRightsAndClosedSelection(t *testing.T) {
	send := `{"method":"triage.send","previewId":"` + hex64 + `","consent":true}`
	for _, access := range []module.AccessView{{}, {Verified: true}, {Verified: true, Tester: true, Blocked: true}, {Tester: true}} {
		for _, params := range []string{prepareAll, send} {
			if _, err := ask(access, params); err != module.ErrDenied {
				t.Error(access, err)
			}
		}
	}
	r, err := ask(tester, prepareAll)
	if err != nil {
		t.Fatal(err)
	}
	c := r.Command.(ipc.ServicesCommand)
	if c.Title != "" || c.Body != "" || !c.Consent || len(c.Selection.Items) != 5 || c.Selection.Items[0] != ipc.TriageItemSystem {
		t.Fatal(c)
	}
	for _, params := range []string{
		`{"method":"triage.prepare","selection":{"items":[]},"consent":false}`,
		`{"method":"triage.prepare","selection":{"items":["system","system"]},"consent":true}`,
		`{"method":"triage.send","previewId":"` + hex64 + `","consent":false}`,
		`{"method":"triage.send","previewId":"` + strings.Repeat("a", 1<<20) + `","consent":true}`,
		`{"method":"triage.send","previewId":"` + strings.Repeat("A", 64) + `","consent":true}`,
	} {
		if _, err := ask(tester, params); err != module.ErrRejected {
			t.Error(params[:40], err)
		}
	}
	for _, extra := range []string{"title", "body", "path", "url"} {
		if _, err := ask(tester, `{"method":"triage.prepare","selection":{"items":[]},"consent":true,"`+extra+`":"private"}`); err == nil {
			t.Error(extra)
		}
	}
}

func TestTimestamps(t *testing.T) {
	for _, ok := range []string{"2026-11-11T12:00:00Z", "2026-11-11T12:00:00.123456789+02:00", "2024-02-29T23:59:60Z"} {
		if !timestamp(ok) {
			t.Error(ok)
		}
	}
	for _, bad := range []string{"private@example.com", "2026-02-29T12:00:00Z", "2026-11-31T12:00:00Z", "2026-11-11T25:00:00Z",
		"+123-11-11T12:00:00Z", "2026-11-11T12:00:00++1:00", "2026-11-11T12:00:00Z private"} {
		if timestamp(bad) {
			t.Error(bad)
		}
	}
}

func contextMap() map[string]any {
	var v map[string]any
	_ = json.Unmarshal([]byte(`{"app_version":"0.0.0","app_channel":"nightly","game":"none","game_version":null,
	"system":{},"telemetry_summary":null,"posthog_session_id":null,
	"consent":{"version":"triage-v2","items":[],"accepted_at":"2026-11-10T12:00:00+00:00"}}`), &v)
	return v
}

type fixture struct {
	preview ipc.TriagePreview
	context map[string]any
}

func newFixture() *fixture {
	return &fixture{ipc.TriagePreview{ID: hex64, Channel: "nightly", Packet: ipc.TriagePacket{
		ID: "15350000-0000-0000-0000-000000000001", Title: privateText, Body: privateText,
		Attachments: []ipc.TriageAttachment{}}}, contextMap()}
}

func (f *fixture) view() (Preview, error) {
	f.preview.Packet.Context, _ = json.Marshal(f.context)
	return view(&f.preview)
}

func (f *fixture) set(path string, value any) {
	keys := strings.Split(path, ".")
	m := f.context
	for _, k := range keys[:len(keys)-1] {
		m = m[k].(map[string]any)
	}
	m[keys[len(keys)-1]] = value
}

func (f *fixture) attach(content string) *ipc.TriageAttachment {
	f.preview.Packet.Attachments = append(f.preview.Packet.Attachments,
		ipc.TriageAttachment{Kind: "app_log", Content: content, Sha256: services.ContentHash([]byte(content))})
	return &f.preview.Packet.Attachments[len(f.preview.Packet.Attachments)-1]
}

func parse(s string) (v any) { _ = json.Unmarshal([]byte(s), &v); return v }

func TestExactPayload(t *testing.T) {
	f := newFixture()
	f.set("system", parse(`{"os":{"name":"Windows","version":"10.0.0","build":"26100"},"cpu":{"cores":8},
	"gpu":[{"driver_version":"1.2.3"}],"ram_gb":16,"obs_active":false,"overlays_active":["Vantare"],
	"displays":[{"width":1440,"height":900,"hz":60,"dpi_scale":1,"primary":true}]}`))
	f.set("telemetry_summary", parse(`{"errors":[{"type":"ServicesCommandFailure","message":"ServicesCommandFailure","fingerprint":"`+
		hex64+`"}],"events":[{"name":"ServicesCommandSuccess","at":"2026-11-10T12:00:00Z"}]}`))
	f.attach(`[{"level":"ERROR","module":"services","relative_ms":100}]`)
	out, err := f.view()
	if err != nil {
		t.Fatal(err)
	}
	// Claves ordenadas, con la sangría de serde_json.
	if !strings.HasPrefix(out.Payload, "{\n  \"p_attachments\": [\n    {\n      \"content\": ") {
		t.Fatal(out.Payload[:80])
	}
	at := 0
	for _, key := range []string{"p_body", "p_channel", "p_context", "app_channel", "app_version", "accepted_at", "items", "version",
		"game", "game_version", "posthog_session_id", "system", "telemetry_summary", "p_id", "p_title"} {
		i := strings.Index(out.Payload[at:], `"`+key+`":`)
		if i < 0 {
			t.Fatal(key)
		}
		at += i
	}
}

func TestUnexpectedContentNeverReachesTheRenderer(t *testing.T) {
	long := func(n int) string { return "[" + strings.Repeat(" ", n) + "]" }
	for name, change := range map[string]func(*fixture){
		"prosa":        func(f *fixture) { f.preview.Packet.Title = "private tester prose" },
		"cuenta":       func(f *fixture) { f.set("account", "private-account") },
		"equipo":       func(f *fixture) { f.set("system.os", map[string]any{"name": "private-computer"}) },
		"ruta":         func(f *fixture) { f.set("system.path", "D:/private") },
		"sesión":       func(f *fixture) { f.set("posthog_session_id", "private-session") },
		"sistema null": func(f *fixture) { f.set("system", nil) },
		"disco":        func(f *fixture) { f.set("system.cpu", map[string]any{"cores": 8, "model": "x"}) },
		"gpu extra":    func(f *fixture) { f.set("system.gpu", parse(`[{"driver_version":"1.2.3","model":"x"}]`)) },
		"gpu vacía":    func(f *fixture) { f.set("system.gpu", parse(`[{}]`)) },
		"seis apps":    func(f *fixture) { f.set("system.overlays_active", parse(`["OBS","OBS","OBS","OBS","OBS","OBS"]`)) },
		"17 pantallas": func(f *fixture) { f.set("system.displays", parse("["+strings.Repeat("{},", 16)+"{}]")) },
		"ram":          func(f *fixture) { f.set("system.ram_gb", -1) },
		"núcleos":      func(f *fixture) { f.set("system.cpu", parse(`{"cores":1.5}`)) },
		"versión":      func(f *fixture) { f.set("app_version", "1.0.0-ada") },
		"mensaje": func(f *fixture) {
			f.set("telemetry_summary", parse(`{"errors":[{"type":"ServicesCommandFailure","message":"private","fingerprint":"`+hex64+`"}],"events":[]}`))
		},
		"id":         func(f *fixture) { f.preview.ID = "bad-id" },
		"id paquete": func(f *fixture) { f.preview.Packet.ID = "bad-id" },
		"juego":      func(f *fixture) { f.set("game", "private-process") },
		"registro": func(f *fixture) {
			f.attach(`[{"level":"INFO","module":"services","relative_ms":1,"message":"private log"}]`)
		},
		"huella":        func(f *fixture) { f.attach("[]").Sha256 = strings.Repeat("0", 64) },
		"dos":           func(f *fixture) { f.attach("[]"); f.attach("[]") },
		"tipo":          func(f *fixture) { f.attach("[]").Kind = "screenshot" },
		"largo":         func(f *fixture) { f.attach(long(previewLimit - 1)) },
		"total":         func(f *fixture) { f.attach(long(previewLimit - 2)) },
		"canal":         func(f *fixture) { f.set("app_channel", "testers") },
		"consent v":     func(f *fixture) { f.set("consent.version", "triage-v3") },
		"consent raro":  func(f *fixture) { f.set("consent.items", []any{"private_path"}) },
		"consent doble": func(f *fixture) { f.set("consent.items", []any{"system", "system"}) },
	} {
		f := newFixture()
		change(f)
		if _, err := f.view(); err != module.ErrRejected {
			t.Error(name, err)
		}
	}
}

func TestRepliesOfOtherFamiliesAreRejected(t *testing.T) {
	prepare, _ := ask(tester, prepareAll)
	send, _ := ask(tester, `{"method":"triage.send","previewId":"`+hex64+`","consent":true}`)
	for _, c := range []struct {
		r     *module.Remote
		reply ipc.ServicesReply
	}{
		{prepare, ipc.ServicesReply{Result: ipc.ServicesReplyError, Message: "private core error"}},
		{send, ipc.ServicesReply{Result: ipc.ServicesReplyTriagePreview}},
	} {
		if _, err := c.r.Done(nil, c.reply, nil); err != module.ErrRejected {
			t.Error(err)
		}
	}
	if p, err := send.Done(nil, ipc.ServicesReply{Result: ipc.ServicesReplyTesting}, nil); err != nil || p == nil {
		t.Error(err)
	}
}
