package calendar

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var monday = time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC).UnixMilli()

// week publica una serie continua "daily" y una semanal "weekly" los jueves.
func week(from, until string) string {
	return `{"version":1,"timezone":"UTC","validFrom":"` + from + `","validUntil":"` + until + `","series":[
	{"id":"daily","name":"Diaria, LMU","track":"Spa (WEC)","vehicleClass":"GT3","licenseLabel":"B","recurrence":{"kind":"interval","intervalMinutes":60}},
	{"id":"weekly","name":"Semanal","track":"Sebring","vehicleClass":"LMP2","licenseLabel":"S","eventKind":"weekly","eventDurationMin":60,
	"recurrence":{"kind":"weekly-slots","days":["Thu"],"timesUTC":["12:00"]}}]}`
}

var thisWeek = week("2026-10-08T00:00:00Z", "2026-10-15T00:00:00Z")

func setup(t *testing.T) (*store, string) {
	t.Helper()
	base := t.TempDir()
	put(t, base, "official-schedule.json", thisWeek)
	s := newStore(base)
	s.load()
	s.loadConfig()
	return &s, base
}

func put(t *testing.T, base, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(base, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func get(base, name string) string { b, _ := os.ReadFile(filepath.Join(base, name)); return string(b) }

func kind(err error) string { return kindOf(err) }

func TestLoadAndRefresh(t *testing.T) {
	s, base := setup(t)
	if s.view.Official == nil || s.view.InvalidCache {
		t.Fatal("no cargó")
	}
	put(t, base, "official-schedule.json", "{broken")
	if v := s.load(); v.Official == nil || !v.InvalidCache {
		t.Fatal("un documento roto no borra la semana conocida")
	}
	put(t, base, "calendar-following.json", `{"seriesIds":["a","a"]}`)
	put(t, base, "calendar-prefs.json", `{"utc":true,"other":1}`)
	put(t, base, "calendar-stamps.json", `{"checked":5,"updated":-1}`)
	v := s.load()
	if !v.InvalidCache || len(v.Following) != 0 || !v.Utc || v.Checked != 0 {
		t.Fatal(v)
	}
	next := week("2026-10-15T00:00:00Z", "2026-10-22T00:00:00Z")
	v, err := s.refreshed(&next, nil)
	if err != nil || v.Official.ValidFrom != "2026-10-15T00:00:00Z" || v.Previous.ValidFrom != "2026-10-08T00:00:00Z" {
		t.Fatal(err, v.Official, v.Previous)
	}
	old := week("2026-10-01T00:00:00Z", "2026-10-08T00:00:00Z")
	if v, _ = s.refreshed(&old, nil); v.Official.ValidFrom != "2026-10-15T00:00:00Z" {
		t.Fatal("retrocedió")
	}
	bad := "{}"
	if _, err := s.refreshed(&bad, nil); kind(err) != "rejected" {
		t.Fatal(err)
	}
}

func TestPreferenceRevisions(t *testing.T) {
	s, base := setup(t)
	view := s.loadConfig()
	empty := *view.PrefsRevision
	if empty != revision(nil) || view.Documents.Alerts != "ready" {
		t.Fatal(view)
	}
	if _, err := s.setUtc(true, "nope"); kind(err) != "rejected" {
		t.Fatal(err)
	}
	// Sin cambio no se crea el archivo.
	if _, err := s.setUtc(false, empty); err != nil || get(base, prefsFile) != "" {
		t.Fatal(err)
	}
	saved, err := s.setUtc(true, empty)
	if err != nil || !saved.Utc || get(base, prefsFile) != "{\n  \"utc\": true\n}" || !s.view.Utc {
		t.Fatal(err, get(base, prefsFile))
	}
	if _, err := s.setUtc(false, empty); kind(err) != "calendarConflict" {
		t.Fatal(err)
	}
	put(t, base, prefsFile, `{"utc":true,"future":{"x":1}}`)
	view = s.loadConfig()
	if _, err := s.setUtc(false, *view.PrefsRevision); err != nil || !strings.Contains(get(base, prefsFile), `"future"`) {
		t.Fatal("perdió campos ajenos", get(base, prefsFile))
	}
	for name, content := range map[string]string{prefsFile: "[]", followingFile: `{"seriesIds":[],"x":1}`,
		alertsFile: `{"leadMin":7}`} {
		put(t, base, name, content)
	}
	view = s.loadConfig()
	if view.Documents != (DocumentStates{"protected", "protected", "protected"}) || view.PrefsRevision != nil {
		t.Fatal(view.Documents)
	}
	if _, err := s.setUtc(true, empty); kind(err) != "protected" || get(base, prefsFile) != "[]" {
		t.Fatal(err)
	}
}

func TestFollow(t *testing.T) {
	s, base := setup(t)
	now := monday + 3600_000
	rev := func() string { return *s.loadConfig().FollowingRevision }
	for _, c := range []struct {
		id   string
		at   int64
		want string
	}{{"missing", now, "rejected"}, {" ", now, "rejected"}, {"daily", monday - 1, "calendarScheduleUnavailable"}} {
		if _, err := s.follow(c.id, true, rev(), c.at); kind(err) != c.want {
			t.Error(c.id, err)
		}
	}
	if _, err := s.follow("daily", true, rev(), now); err != nil || get(base, followingFile) != "{\n  \"seriesIds\": [\n    \"daily\"\n  ]\n}" {
		t.Fatal(err, get(base, followingFile))
	}
	if v, err := s.follow("daily", false, rev(), now); err != nil || len(v.Following) != 0 ||
		get(base, followingFile) != "{\n  \"seriesIds\": []\n}" {
		t.Fatal(err, get(base, followingFile))
	}
}

func TestSaveAlerts(t *testing.T) {
	s, base := setup(t)
	now := monday + 3600_000
	thursdayNoon := (monday + 12*3600_000) / 1000
	rev := func() string { return *s.loadConfig().AlertsRevision }
	with := func(change func(*Alerts)) Alerts {
		a := defaultAlerts()
		change(&a)
		return a
	}
	band := func(id string) Band { return Band{id, 0, 1440, "all", "each"} }
	for name, c := range map[string]struct {
		a    Alerts
		want string
	}{
		"antelación":         {with(func(a *Alerts) { a.LeadMin = 7 }), "rejected"},
		"franja vacía":       {with(func(a *Alerts) { a.Bands = []Band{{"daily", 10, 10, "all", "each"}} }), "rejected"},
		"franja repetida":    {with(func(a *Alerts) { a.Bands = []Band{band("daily"), band("daily")} }), "rejected"},
		"franja en semanal":  {with(func(a *Alerts) { a.Bands = []Band{band("weekly")} }), "rejected"},
		"salida inventada":   {with(func(a *Alerts) { a.Slots = []Slot{{"weekly", thursdayNoon + 60}} }), "rejected"},
		"salida pasada":      {with(func(a *Alerts) { a.Slots = []Slot{{"weekly", monday/1000 - 60}} }), "rejected"},
		"salida de continua": {with(func(a *Alerts) { a.Slots = []Slot{{"daily", thursdayNoon}} }), "rejected"},
		"armar al guardar":   {with(func(a *Alerts) { a.AutoLaunch = true }), "rejected"},
	} {
		if _, err := s.saveAlerts(c.a, rev(), now); kind(err) != c.want {
			t.Error(name, err)
		}
	}
	if get(base, alertsFile) != "" {
		t.Fatal("se escribió")
	}
	good := with(func(a *Alerts) { a.Bands, a.Slots = []Band{band("daily")}, []Slot{{"weekly", thursdayNoon}} })
	if _, err := s.saveAlerts(good, rev(), now); err != nil {
		t.Fatal(err)
	}
	// Lo ya guardado se conserva aunque su semana haya pasado.
	good.NotifyWeek = false
	if _, err := s.saveAlerts(good, rev(), monday+30*day); err != nil {
		t.Fatal(err)
	}
	other := good
	other.Bands = append(slices.Clone(good.Bands), band("new"))
	if _, err := s.saveAlerts(other, rev(), monday+30*day); kind(err) != "calendarScheduleUnavailable" {
		t.Fatal(err)
	}
	if v, err := s.armAutoLaunch(rev()); err != nil || !v.Alerts.AutoLaunch {
		t.Fatal(err)
	}
}

func TestAlertsWireMustBeComplete(t *testing.T) {
	full := `{"leadMin":10,"bands":[{"seriesId":"qa","from":1,"to":2,"days":"all","mode":"each"}],"slots":[],
	"channels":{"windows":true,"inTrack":true,"sound":false},"autoLaunch":false,"notifyWeek":true}`
	if _, err := completeAlerts([]byte(full)); err != nil {
		t.Fatal(err)
	}
	for _, cut := range []string{`"leadMin":10,`, `,"notifyWeek":true`, `,"sound":false`, `,"days":"all"`, `,"mode":"each"`} {
		if _, err := completeAlerts([]byte(strings.Replace(full, cut, "", 1))); err == nil {
			t.Error(cut)
		}
	}
	if _, err := completeAlerts([]byte(strings.Replace(full, `"to":2`, `"to":2,"extra":true`, 1))); err == nil {
		t.Error("extra")
	}
	var legacy Alerts
	if err := json.Unmarshal([]byte(`{}`), &legacy); err != nil || legacy.LeadMin != 10 || !legacy.Channels.Windows {
		t.Fatal(err, legacy)
	}
}

func TestICSEscapingFoldingAndLimits(t *testing.T) {
	var out strings.Builder
	input := "SUMMARY:" + strings.Repeat("ñ🚗é", 50)
	fold(&out, input)
	for _, line := range strings.Split(out.String(), "\r\n") {
		if len(line) > 75 {
			t.Fatal(line)
		}
	}
	if strings.TrimSuffix(strings.ReplaceAll(out.String(), "\r\n ", ""), "\r\n") != input {
		t.Fatal("pliegue")
	}
	s, _ := setup(t)
	view, err := s.prepareICS("events", true, monday)
	if err != nil || view.Total != 1 || !strings.Contains(view.Calendar, "TRIGGER:-PT10M") || len(view.PreparedHash) != 64 {
		t.Fatal(err, view)
	}
	p := *s.view.Official
	p.Series = slices.Clone(p.Series[1:])
	p.Series[0].ID, p.Series[0].Name = "id,semi;x\nBEGIN:VTODO", "Name\r\nEND:VCALENDAR"
	calendar, _, _, err := export(&p, nil, &s.config.Alerts, "all", false, monday)
	if err != nil || strings.Contains(strings.ReplaceAll(calendar, "\r\n", ""), "\n") ||
		strings.Contains(calendar, "\r\nBEGIN:VTODO") || !strings.Contains(calendar, `UID:id\,semi\;x\nBEGIN:VTODO-`) {
		t.Fatal(err, calendar)
	}
	p.Series[0].Name = strings.Repeat("x", icsLimit)
	if _, _, _, err := export(&p, nil, &s.config.Alerts, "all", false, monday); kind(err) != "calendarExportTooLarge" {
		t.Fatal(err)
	}
	if _, _, _, err := export(&p, nil, &s.config.Alerts, "all", false, -1); kind(err) != "rejected" {
		t.Fatal(err)
	}
}

func TestHistory(t *testing.T) {
	s, base := setup(t)
	if v := s.history(); v.InvalidCache || len(v.Weeks) != 0 {
		t.Fatal(v)
	}
	entry := func(from, until int, id string) string {
		return `{"from":` + itoa(int64(from)) + `,"until":` + itoa(int64(until)) + `,"seenAt":1,"tracks":[{"seriesId":"` + id + `","name":"n","track":"t"}]}`
	}
	put(t, base, "calendar-history.json", `{"extra":1,"weeks":[`+entry(20, 30, "b")+","+entry(10, 20, "a")+`]}`)
	if v := s.history(); v.InvalidCache || v.Weeks[0].From != 10 {
		t.Fatal(v)
	}
	for _, bad := range []string{`{"weeks":[` + entry(10, 10, "a") + `]}`, `{"weeks":[` + entry(1, 2, "a") + "," + entry(1, 3, "a") + `]}`,
		`{"weeks":[` + entry(1, 2, " ") + `]}`, `{}`, `{"weeks":null}`} {
		put(t, base, "calendar-history.json", bad)
		if v := s.history(); !v.InvalidCache || len(v.Weeks) != 0 {
			t.Error(bad)
		}
	}
}

func TestFeed(t *testing.T) {
	s, base := setup(t)
	layout := filepath.Join(base, "overlay-layout.json")
	put(t, base, alertsFile, `{"bands":[{"seriesId":"daily","from":0,"to":1440}]}`)
	p := publisher{layout: layout}
	now := time.UnixMilli(monday + 10*minute)
	s.tickFeed(&p, now, true, false)
	first := get(base, "session-alerts-feed.json")
	if !strings.Contains(first, `"id":"daily:`) || !strings.HasPrefix(first, `{"version":1,"updatedAtMs":`) {
		t.Fatal(first)
	}
	s.tickFeed(&p, now.Add(2*time.Second), true, false)
	if get(base, "session-alerts-feed.json") != first {
		t.Fatal("reescribió sin cambios antes de 5 s")
	}
	// En pista no salen las franjas, y sin derechos se vacía.
	s.tickFeed(&p, now.Add(6*time.Second), true, true)
	if !strings.Contains(get(base, "session-alerts-feed.json"), `"events":[]`) {
		t.Fatal(get(base, "session-alerts-feed.json"))
	}
}
