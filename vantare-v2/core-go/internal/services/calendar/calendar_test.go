package calendar

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/services"
	"vantare/core/internal/services/config"
	. "vantare/core/internal/services/servicestest"
)

const root = "../../../../"

func read(t *testing.T, path string) []byte {
	data, err := os.ReadFile(root + path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

var now = time.Date(2026, 10, 14, 17, 55, 0, 0, time.UTC)

func build(s *Server) config.BuildConfig {
	return config.BuildConfig{Supabase: s.Base, AnonKey: "public-test-anon"}
}

func wrap(schedule string) Reply { return Reply{200, `[{"schedule":` + schedule + `}]`} }

const complete = `{"version":1,"timezone":"UTC","validFrom":"2026-10-01T00:00:00Z","validUntil":"2026-11-01T00:00:00Z","series":[{"id":"daily","name":"Daily","track":"Sebring","vehicleClass":"LMGT3","licenseLabel":"Bronze","recurrence":{"kind":"interval","intervalMinutes":15}},{"id":"weekly","name":"Weekly","track":"Spa","vehicleClass":"LMP2","licenseLabel":"Silver","recurrence":{"kind":"weekly-slots","days":["Tue"],"timesUTC":["20:00"]}}]}`
const noHours = `{"version":1,"timezone":"UTC","validFrom":"2026-10-01T00:00:00Z","validUntil":"2026-11-01T00:00:00Z","series":[{"id":"weekly","name":"Weekly","track":"Spa","vehicleClass":"LMP2","licenseLabel":"Silver","recurrence":{"kind":"weekly-slots","days":[],"timesUTC":[]}}]}`

func TestSharedCorpusIsCheckedBeforeIPC(t *testing.T) {
	var cases []struct {
		Name        string
		Document    map[string]any
		SeriesCount *int
		Valid       bool
	}
	d := json.NewDecoder(bytes.NewReader(read(t, "fixtures/calendar/cases.json")))
	d.UseNumber() // 1.0 debe llegar como 1.0
	if err := d.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	s := Start(t)
	for _, c := range cases {
		if c.SeriesCount != nil {
			template := c.Document["series"].([]any)[0].(map[string]any)
			series := []any{}
			for i := range *c.SeriesCount {
				row := maps.Clone(template)
				row["id"] = fmt.Sprintf("series-%d", i)
				series = append(series, row)
			}
			c.Document["series"] = series
		}
		doc, _ := json.Marshal(c.Document)
		s.Script(wrap(string(doc)))
	}
	h := HTTP(t)
	for _, c := range cases {
		if _, err := Current(h, build(s)); (err == nil) != c.Valid {
			t.Error(c.Name, err)
		}
	}
}

func TestPublishedCalendarAndPublicRPC(t *testing.T) {
	real := read(t, "native/hub/reference/fixtures/calendar-lmu-2026-10-06.json")
	s := Start(t, wrap(string(real)), Reply{200, "[]"}, Reply{200, "[{}]"}, Reply{200, `[{"schedule":{}},{"schedule":{}}]`}, Reply{503, "{}"})
	h := HTTP(t)
	if got, err := Current(h, build(s)); err != nil || got == nil {
		t.Fatal(err)
	}
	if got, err := Current(h, build(s)); err != nil || got != nil {
		t.Fatal(err)
	}
	for _, want := range []error{services.ErrProtocol, services.ErrProtocol, services.ErrOffline} {
		_, err := Current(h, build(s))
		IsErr(t, err, want)
	}
	for _, r := range s.Requests() {
		if r.URI != "/rest/v1/rpc/race_schedule_current" || r.Header.Get("Apikey") != "public-test-anon" || r.Body != "{}" {
			t.Fatal(r.URI, r.Body)
		}
	}
	_, err := Current(h, config.BuildConfig{Supabase: s.Base})
	IsErr(t, err, services.ErrUnconfigured)
}

func TestBackupOnlyWhenOfficialIsMissingOrInvalid(t *testing.T) {
	page := string(read(t, "native/services/src/testdata/racecontrol-daily.html"))
	h := HTTP(t)
	for _, c := range []struct {
		replies          []Reply
		schedule, backup bool
		err              error
	}{
		{[]Reply{wrap(complete)}, true, false, nil},
		{[]Reply{wrap(noHours), {200, page}}, false, true, nil},
		{[]Reply{{503, "{}"}, {200, page}}, false, true, nil},
		{[]Reply{{503, "{}"}, {503, "{}"}}, false, false, services.ErrOffline},
		{[]Reply{wrap(noHours), {503, "{}"}}, false, false, services.ErrProtocol},
	} {
		s := Start(t, c.replies...)
		schedule, backup, err := Refresh(h, build(s), s.Base, now)
		if err != c.err || (schedule != nil) != c.schedule || (backup != nil) != c.backup || len(s.Requests()) != len(c.replies) {
			t.Error(c, err)
		}
		if backup != nil && !strings.Contains(*backup, "racecontrol") {
			t.Error(*backup)
		}
	}
}

func TestPageBecomesTheDailyScheduleContract(t *testing.T) {
	text, err := fromPage(string(read(t, "native/services/src/testdata/racecontrol-daily.html")), now)
	if err != nil || text == nil {
		t.Fatal(err)
	}
	var doc, hub map[string]any
	json.Unmarshal([]byte(*text), &doc)
	json.Unmarshal(read(t, "native/hub/reference/fixtures/calendar-racecontrol-fallback.json"), &hub)
	series := doc["series"].([]any)
	if doc["validFrom"] != "2026-10-13T00:00:00Z" || doc["validUntil"] != "2026-10-20T00:00:00Z" || len(series) != 3 {
		t.Fatal(doc["validFrom"], doc["validUntil"], len(series))
	}
	by := func(name string) map[string]any {
		for _, s := range series {
			if row := s.(map[string]any); row["name"] == name {
				return row
			}
		}
		t.Fatal(name)
		return nil
	}
	mclaren, elms := by("Logitech McLaren G Challenge Winter - Q2"), by("ELMS Super 60")
	interval := func(row map[string]any) any { return row["recurrence"].(map[string]any)["intervalMinutes"] }
	if mclaren["id"] != "beginner-logitech-mclaren-g-challenge-winter-q2" || interval(mclaren) != 45.0 ||
		mclaren["eventDurationMin"] != 30.0 || mclaren["raceDurationMin"] != 19.0 || mclaren["source"] != "racecontrol" ||
		interval(elms) != 90.0 || elms["eventDurationMin"] != 73.0 {
		t.Fatal(mclaren, elms)
	}
	// 20:00 UTC cae en una salida del patrón deducido.
	base := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	at := time.Date(2026, 10, 14, 20, 0, 0, 0, time.UTC)
	if ((at.Unix()-base.Unix())/60-int64(mclaren["startOffsetMinute"].(float64)))%45 != 0 {
		t.Fatal("desfase")
	}
	keys := func(v any) []string { return slices.Sorted(maps.Keys(v.(map[string]any))) }
	first := hub["series"].([]any)[0].(map[string]any)
	if !slices.Equal(keys(hub), keys(doc)) || !slices.Equal(keys(first), keys(series[0])) ||
		!slices.Equal(keys(first["recurrence"]), keys(series[0].(map[string]any)["recurrence"])) {
		t.Fatal("forma distinta a la del Hub")
	}
	if got, err := fromPage("<html></html>", now); err != nil || got != nil {
		t.Fatal(err)
	}
}

func TestMomentsDurationsAndIrregularSeries(t *testing.T) {
	december := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		text      string
		now, want time.Time
	}{
		{"14 Oct at 8:00pm", now, time.Date(2026, 10, 14, 20, 0, 0, 0, time.UTC)},
		{"14 Oct at 12:15am", now, time.Date(2026, 10, 14, 0, 15, 0, 0, time.UTC)},
		{"1 Jan at 1:00am", december, time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)},
		{"nonsense", now, time.Time{}},
	} {
		if got, _ := moment(c.text, c.now); !got.Equal(c.want) {
			t.Error(c.text, got)
		}
	}
	for text, want := range map[string]uint32{"44 minutes": 44, "1H 13 MINUTES": 73, "2 hours": 120, "soon": 0} {
		if got, _ := duration(text); got != want {
			t.Error(text, got)
		}
	}
	at := func(h, m int) time.Time { return time.Date(2026, 10, 14, h, m, 0, 0, time.UTC) }
	if seriesRow(card{"beginner", "Irregular", "Monza", 30, []time.Time{at(18, 0), at(18, 45), at(19, 40)}}) != nil {
		t.Fatal("irregular")
	}
}
