// Package calendar valida el horario publicado antes de entregarlo al Hub y, si
// falta, lo deduce de la portada de RaceControl.
package calendar

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
	"vantare/core/internal/services/config"
)

// RaceControlURL es el respaldo de solo lectura de las series diarias.
const RaceControlURL = "https://racecontrol.gg/"

// kind describe un campo del contrato: nombre y tipo admitido. Sin "?" es
// obligatorio; "?n" admite null.
type shape map[string]string

var (
	seriesShape = shape{"id": "s", "name": "s", "track": "s", "vehicleClass": "s", "licenseLabel": "s",
		"recurrence": "o", "classes": "?a", "raceDurationMin": "?nu", "eventDurationMin": "?nu", "sessions": "?a",
		"tier": "?s", "eventKind": "?s", "format": "?s", "setup": "?s", "assists": "?s", "tyreWarmers": "?b",
		"tyres": "?nu", "splits": "?nu", "safetyRating": "?s", "veLimit": "?nu", "notes": "?a", "source": "?s",
		"startOffsetMinute": "?i"}
	sessionShape = shape{"name": "s", "durationMin": "u", "estimated": "?b"}
)

func typed(value any, kind string) bool {
	switch kind {
	case "s":
		_, ok := value.(string)
		return ok
	case "b":
		_, ok := value.(bool)
		return ok
	case "a":
		_, ok := value.([]any)
		return ok
	case "o":
		_, ok := value.(map[string]any)
		return ok
	case "u", "i":
		n, ok := value.(json.Number)
		if !ok {
			return false
		}
		v, err := n.Int64()
		return err == nil && (kind == "i" || v >= 0 && v <= math.MaxUint32)
	}
	return false
}

// object exige los campos de la forma; los desconocidos se ignoran.
func object(value any, s shape) (map[string]any, bool) {
	fields, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	for name, kind := range s {
		optional := strings.HasPrefix(kind, "?")
		kind = strings.TrimPrefix(kind, "?")
		nullable := strings.HasPrefix(kind, "n")
		kind = strings.TrimPrefix(kind, "n")
		field, present := fields[name]
		switch {
		case !present && optional, present && field == nil && nullable:
		case !present || !typed(field, kind):
			return nil, false
		}
	}
	return fields, true
}

func list(value any) []any { l, _ := value.([]any); return l }

func strs(value any, ok func(string) bool) bool {
	return !slices.ContainsFunc(list(value), func(v any) bool { s, is := v.(string); return !is || !ok(s) })
}

func clockTime(text string) bool {
	_, err := time.Parse("15:04", text)
	return err == nil && len(text) == 5
}

var weekdays = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

func validRecurrence(value any) bool {
	r, ok := object(value, shape{"kind": "s", "intervalMinutes": "?i", "days": "?a", "timesUTC": "?a"})
	if !ok || !strs(r["days"], func(string) bool { return true }) || !strs(r["timesUTC"], func(string) bool { return true }) {
		return false
	}
	switch r["kind"] {
	case "interval":
		n, ok := r["intervalMinutes"].(json.Number)
		if !ok {
			return false
		}
		minutes, _ := n.Int64()
		return minutes >= 1 && minutes <= 10080
	case "weekly-slots":
		return len(list(r["days"])) > 0 && len(list(r["timesUTC"])) > 0 &&
			strs(r["days"], func(d string) bool { return slices.Contains(weekdays, d) }) && strs(r["timesUTC"], clockTime)
	}
	return false
}

func validSchedule(value any) bool {
	s, ok := object(value, shape{"version": "u", "timezone": "s", "validFrom": "s", "validUntil": "s", "series": "a"})
	if !ok {
		return false
	}
	from, err1 := time.Parse(time.RFC3339, s["validFrom"].(string))
	until, err2 := time.Parse(time.RFC3339, s["validUntil"].(string))
	series := list(s["series"])
	if err1 != nil || err2 != nil || s["version"] != json.Number("1") || s["timezone"] != "UTC" ||
		!until.After(from) || len(series) < 1 || len(series) > 256 {
		return false
	}
	ids := map[string]bool{}
	for _, value := range series {
		row, ok := object(value, seriesShape)
		if !ok || !strs(row["notes"], func(string) bool { return true }) {
			return false
		}
		for _, class := range list(row["classes"]) {
			if _, ok := object(class, shape{"name": "s"}); !ok {
				return false
			}
		}
		for _, session := range list(row["sessions"]) {
			if _, ok := object(session, sessionShape); !ok {
				return false
			}
		}
		id := row["id"].(string)
		if strings.TrimSpace(id) == "" || strings.TrimSpace(row["name"].(string)) == "" || ids[id] || !validRecurrence(row["recurrence"]) {
			return false
		}
		ids[id] = true
	}
	return true
}

// Refresh da el horario oficial y, si falta, es inválido o falla, el respaldo.
func Refresh(h *services.Http, build config.BuildConfig, racecontrol *url.URL, now time.Time) (schedule, fallback *string, err error) {
	schedule, err = Current(h, build)
	if err != nil || schedule == nil {
		backup, backupErr := Fetch(h, racecontrol, now)
		if backupErr == nil {
			fallback = backup
		}
	}
	if err != nil {
		if fallback == nil {
			return nil, nil, err
		}
		if errors.Is(err, services.ErrProtocol) {
			fmt.Fprintln(os.Stderr, "calendar: agenda oficial inválida; usando respaldo RaceControl")
		}
		schedule = nil
	}
	// Las respuestas escapadas deben caber juntas en un marco IPC.
	data, err := jsonx.Marshal(struct {
		Schedule *string `json:"schedule"`
		Fallback *string `json:"fallback"`
	}{schedule, fallback})
	if err != nil {
		return nil, nil, services.ErrProtocol
	}
	if len(data) > ipc.MaxFrame-1024 {
		return nil, nil, services.ErrTooLarge
	}
	return schedule, fallback, nil
}

// Current es el horario oficial; nil si no hay publicación.
func Current(h *services.Http, build config.BuildConfig) (*string, error) {
	if build.Supabase == nil || strings.TrimSpace(build.AnonKey) == "" {
		return nil, services.ErrUnconfigured
	}
	u, err := services.Join(build.Supabase, "rest/v1/rpc/race_schedule_current")
	if err != nil {
		return nil, err
	}
	// RPC pública de solo lectura; no requiere sesión.
	response, err := h.PostJSON(u, struct{}{}, build.AnonKey, build.AnonKey)
	if err != nil {
		return nil, err
	}
	if err := response.Success(); err != nil {
		return nil, err
	}
	var rows []map[string]any
	d := json.NewDecoder(bytes.NewReader(response.Body))
	d.UseNumber()
	if d.Decode(&rows) != nil || rows == nil || d.More() || len(rows) > 1 {
		return nil, services.ErrProtocol
	}
	if len(rows) == 0 {
		return nil, nil
	}
	value, ok := rows[0]["schedule"]
	if !ok || !validSchedule(value) {
		return nil, services.ErrProtocol
	}
	data, err := jsonx.Marshal(value)
	if err != nil {
		return nil, services.ErrProtocol
	}
	text := string(data)
	return &text, nil
}
