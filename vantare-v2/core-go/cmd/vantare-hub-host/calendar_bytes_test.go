//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/calendar"
	"vantare/core/internal/hubhost/module"
)

// Los archivos del Calendario quedan como los deja Rust (writer_bytes.rs).
func TestCalendarBytes(t *testing.T) {
	frozen := func(name string) []byte {
		data, err := os.ReadFile("../../../native/hub-host/fixtures/writer-bytes/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	dir := t.TempDir()
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("calendar-prefs.json", []byte(`{"utc":false,"future":{"z":0,"a":[{"z":2,"a":1},3]}}`))
	write("calendar-following.json", []byte(`{"seriesIds":["qa2","qa1"]}`))
	alerts := frozen("calendar-alerts.json")
	var initial bytes.Buffer
	if err := json.Compact(&initial, alerts); err != nil {
		t.Fatal(err)
	}
	// Guardado primero con 10 minutos y avisando la semana, como en Rust.
	before := strings.NewReplacer(`"leadMin":15`, `"leadMin":10`, `"notifyWeek":false`, `"notifyWeek":true`).Replace(initial.String())
	write("calendar-alerts.json", []byte(before))

	var out bytes.Buffer
	session, err := hubhost.NewSession(hubhost.Options{Core: signedIn{}, Out: &out,
		Modules: []module.Module{calendar.New(calendar.Options{Base: dir, Layout: filepath.Join(dir, "layout.json")})}})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, err := session.Tick(session.Now(), func() bool { return false }); err != nil {
		t.Fatal(err)
	}
	var view struct {
		Prefs     string `json:"prefsRevision"`
		Following string `json:"followingRevision"`
		Alerts    string `json:"alertsRevision"`
	}
	receive := func(message string) {
		out.Reset()
		if _, err := session.Receive([]byte(message)); err != nil {
			t.Fatal(message, err)
		}
	}
	ask := func(request string) {
		t.Helper()
		receive(`{"kind":"request","id":1,"request":` + request + `}`)
		var answer struct {
			Kind   string
			Result struct{ Value json.RawMessage }
		}
		raw := out.Bytes()
		if len(raw) < 4 || json.Unmarshal(raw[4:4+binary.LittleEndian.Uint32(raw)], &answer) != nil ||
			answer.Kind != "response" || json.Unmarshal(answer.Result.Value, &view) != nil {
			t.Fatal(request, string(raw))
		}
	}
	same := func(name, fixture string) {
		t.Helper()
		if got, _ := os.ReadFile(filepath.Join(dir, name)); !bytes.Equal(got, frozen(fixture)) {
			t.Errorf("%s: %s", fixture, got)
		}
	}
	receive(`{"kind":"hello","version":74}`)
	ask(`{"method":"calendar.configLoad"}`)
	ask(fmt.Sprintf(`{"method":"calendar.utcSet","utc":true,"expectedRevision":%q}`, view.Prefs))
	ask(fmt.Sprintf(`{"method":"calendar.followSet","seriesId":"qa2","followed":false,"expectedRevision":%q}`, view.Following))
	same("calendar-prefs.json", "calendar-prefs.json")
	same("calendar-following.json", "calendar-following.json")
	save := strings.Replace(before, `"leadMin":10`, `"leadMin":15`, 1)
	ask(fmt.Sprintf(`{"method":"calendar.alertsSave","alerts":%s,"expectedRevision":%q}`, save, view.Alerts))
	same("calendar-alerts.json", "calendar-alerts-save.json")
	ask(fmt.Sprintf(`{"method":"calendar.notifyWeekSet","enabled":false,"expectedRevision":%q}`, view.Alerts))
	same("calendar-alerts.json", "calendar-alerts.json")
}
