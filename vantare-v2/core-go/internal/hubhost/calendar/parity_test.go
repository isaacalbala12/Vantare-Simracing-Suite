package calendar

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/localtime"
)

const root = "../../../../"

func load(t *testing.T, path string, v any) {
	t.Helper()
	data, err := os.ReadFile(root + path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatal(path, err)
	}
}

type sharedCase struct {
	Name        string
	Valid       bool
	SeriesCount int
	Document    map[string]any
}

func shared(t *testing.T) []sharedCase {
	var out []sharedCase
	load(t, "fixtures/calendar/cases.json", &out)
	return out
}

func raw(v any) []byte { b, _ := json.Marshal(v); return b }

func TestSharedDocuments(t *testing.T) {
	for _, c := range shared(t) {
		doc := c.Document
		if c.SeriesCount > 0 {
			series := doc["series"].([]any)
			many := []any{}
			for i := range c.SeriesCount {
				x := map[string]any{}
				for k, v := range series[0].(map[string]any) {
					x[k] = v
				}
				x["id"] = "s" + itoa(int64(i))
				many = append(many, x)
			}
			doc["series"] = many
		}
		data := raw(doc)
		if c.Name == "version_float" {
			data = []byte(strings.Replace(string(data), `"version":1`, `"version":1.0`, 1))
		}
		_, err := Parse(data)
		if (err == nil) != c.Valid {
			t.Errorf("%s: %v", c.Name, err)
		}
	}
}

func TestDatesAndIdentities(t *testing.T) {
	var corpus struct {
		Dates, Identities []struct {
			Value string
			Valid bool
		}
	}
	load(t, "hub-web/fixtures/calendar-validation.json", &corpus)
	for _, row := range corpus.Dates {
		if _, ok := dateMillis(row.Value); ok != row.Valid {
			t.Error(row.Value)
		}
	}
	for _, row := range corpus.Identities {
		if (text(row.Value) && nonblank(row.Value)) != row.Valid {
			t.Errorf("%q", row.Value)
		}
	}
}

func october(t *testing.T) map[string]any {
	var doc map[string]any
	load(t, "native/hub/reference/fixtures/calendar-lmu-2026-10-06.json", &doc)
	return doc
}

func sharedDocument(t *testing.T, name string) map[string]any {
	for _, c := range shared(t) {
		if c.Name == name {
			return c.Document
		}
	}
	t.Fatal(name)
	return nil
}

func TestAgendaMatchesFrozenOracle(t *testing.T) {
	var oracle struct {
		Cases []struct {
			Case, Source, SeriesID string
			StartOffsetMinute      int
			IntervalMinutes        int
			From, Until            int64
			Starts                 []int64
			Causes                 []string
			Alerts                 Alerts
			OffsetSeconds          int
		}
	}
	load(t, "hub-web/fixtures/calendar-agenda-gpui.json", &oracle)
	if len(oracle.Cases) < 30 {
		t.Fatal(len(oracle.Cases))
	}
	for i, c := range oracle.Cases {
		var doc map[string]any
		if c.Source == "october" {
			doc = october(t)
		} else {
			doc = sharedDocument(t, c.Case)
		}
		for _, entry := range doc["series"].([]any) {
			x := entry.(map[string]any)
			if x["id"] == c.SeriesID {
				x["startOffsetMinute"] = c.StartOffsetMinute
				x["recurrence"].(map[string]any)["intervalMinutes"] = c.IntervalMinutes
			}
		}
		p, err := Parse(raw(doc))
		if err != nil {
			t.Fatal(i, c.Case, err)
		}
		var x *Series
		for j := range p.Series {
			if p.Series[j].ID == c.SeriesID {
				x = &p.Series[j]
			}
		}
		got, err := starts(p, x, c.From, c.Until)
		if err != nil || !reflect.DeepEqual(list(got), list(c.Starts)) {
			t.Fatal(i, c.Case, got, err)
		}
		zone := time.FixedZone("", c.OffsetSeconds)
		causes := []string{}
		for _, at := range got {
			causes = append(causes, []string{"none", "band", "slot"}[causeOf(p, x, at, &c.Alerts, localtime.Of(zone))])
		}
		if !reflect.DeepEqual(causes, list(c.Causes)) {
			t.Fatal(i, c.Case, causes, c.Causes)
		}
	}
}

func TestICSMatchesFrozenOracle(t *testing.T) {
	var oracle struct {
		Cases []struct {
			Name, Scope string
			Following   []string
			Alerts      Alerts
			Now         int64
			Total       int
			Preview     []Entry
			UIDs        []string
		}
	}
	load(t, "hub-web/fixtures/calendar-ics-gpui.json", &oracle)
	events := false
	for _, c := range oracle.Cases {
		var doc map[string]any
		if c.Name == "october-2026" {
			doc = october(t)
		} else {
			doc = sharedDocument(t, c.Name)
		}
		p, err := Parse(raw(doc))
		if err != nil {
			t.Fatal(c.Name, err)
		}
		calendar, entries, total, err := export(p, c.Following, &c.Alerts, c.Scope, false, c.Now)
		if err != nil || total != c.Total || !reflect.DeepEqual(entries, list(c.Preview)) {
			t.Fatal(c.Name, c.Scope, total, c.Total, err, entries)
		}
		uids := []string{}
		for _, line := range strings.Split(calendar, "\r\n") {
			if uid, ok := strings.CutPrefix(line, "UID:"); ok {
				uids = append(uids, uid)
			}
		}
		if !reflect.DeepEqual(uids, list(c.UIDs)) {
			t.Fatal(c.Name, c.Scope, uids)
		}
		events = events || c.Name == "october-2026" && c.Scope == "events" && total > 0
	}
	if !events {
		t.Fatal("el oráculo no cubre octubre")
	}
}
