package calendar

// La portada lista las próximas salidas de cada serie diaria (horas UTC); de ahí
// salen intervalo y desfase, en el mismo contrato que el horario oficial. Los
// eventos semanales y especiales no se pueden deducir y no entran.

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

const (
	// La portada ronda los 135 KiB.
	pageLimit = 512 * 1024
	// Práctica (3) y clasificación (8), estimadas como en el horario oficial.
	leadInMinutes = 11
)

// Fetch descarga la portada; nil si no hay series.
func Fetch(h *services.Http, u *url.URL, now time.Time) (*string, error) {
	page, err := h.GetPage(u, pageLimit)
	if err != nil {
		return nil, err
	}
	if err := page.Success(); err != nil {
		return nil, err
	}
	if !utf8.Valid(page.Body) {
		return nil, services.ErrProtocol
	}
	return fromPage(string(page.Body), now.UTC())
}

type card struct {
	tier, name, track string
	minutes           uint32
	times             []time.Time
}

func fromPage(html string, now time.Time) (*string, error) {
	// Semana LMU: de martes 00:00 UTC a martes.
	from := time.Date(now.Year(), now.Month(), now.Day()-(int(now.Weekday())+5)%7, 0, 0, 0, 0, time.UTC)
	var series []map[string]any
	for _, chunk := range strings.Split(html, "scheduled-race-card")[1:] {
		c, ok := parseCard(chunk, now)
		if !ok {
			continue
		}
		row := seriesRow(c)
		if row != nil && !slices.ContainsFunc(series, func(known map[string]any) bool { return known["id"] == row["id"] }) {
			series = append(series, row)
		}
	}
	if len(series) == 0 {
		return nil, nil
	}
	data, err := jsonx.Marshal(map[string]any{
		"version": 1, "timezone": "UTC",
		"validFrom": from.Format(time.RFC3339), "validUntil": from.AddDate(0, 0, 7).Format(time.RFC3339),
		"updated": now.Format("2006-01-02T15:04:05Z07:00"), "sourceNotes": []string{"RaceControl (respaldo)"},
		"series": series,
	})
	if err != nil {
		return nil, services.ErrProtocol
	}
	text := string(data)
	return &text, nil
}

func seriesRow(c card) map[string]any {
	if len(c.times) < 2 {
		return nil
	}
	minutes := func(a, b time.Time) int64 { return (b.Unix() - a.Unix()) / 60 }
	interval := minutes(c.times[0], c.times[1])
	// Solo patrones regulares: una serie con horas sueltas no se puede deducir.
	if interval < 5 || interval > 1440 {
		return nil
	}
	for i := 1; i < len(c.times); i++ {
		if minutes(c.times[i-1], c.times[i]) != interval {
			return nil
		}
	}
	base := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	offset := (minutes(base, c.times[0])%interval + interval) % interval
	race := max(int64(c.minutes)-leadInMinutes, 1)
	license := map[string]string{"beginner": "Bronze SR", "intermediate": "Silver SR", "advanced": "Gold SR"}[c.tier]
	session := func(name string, duration int64) map[string]any {
		return map[string]any{"name": name, "durationMin": duration, "estimated": true}
	}
	return map[string]any{
		"id": slug(c.tier + " " + c.name), "name": c.name, "tier": c.tier, "eventKind": "daily", "format": "solo",
		"licenseLabel": license, "track": c.track, "vehicleClass": "", "classes": []any{},
		"raceDurationMin": race, "eventDurationMin": c.minutes,
		"sessions":          []any{session("practice", 3), session("qualifying", 8), session("race", race)},
		"source":            "racecontrol",
		"startOffsetMinute": offset,
		"recurrence":        map[string]any{"kind": "interval", "intervalMinutes": interval},
	}
}

func between(text, start, end string) (string, bool) {
	_, rest, ok := strings.Cut(text, start)
	if !ok {
		return "", false
	}
	out, _, ok := strings.Cut(rest, end)
	return out, ok
}

// valueAfter es el siguiente fw-semibold tras la etiqueta.
func valueAfter(chunk, label string) (string, bool) {
	_, rest, ok := strings.Cut(chunk, label)
	if !ok {
		return "", false
	}
	value, ok := between(rest, `fw-semibold">`, "</span>")
	return plain(value), ok
}

// plain quita etiquetas y espacios sobrantes.
func plain(html string) string {
	var out strings.Builder
	tag := false
	for _, c := range html {
		switch {
		case c == '<':
			tag = true
		case c == '>':
			tag = false
		case !tag:
			out.WriteRune(c)
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

func decode(text string) string {
	for _, pair := range [][2]string{{"&amp;", "&"}, {"&#39;", "'"}, {"&quot;", `"`}, {"&lt;", "<"}, {"&gt;", ">"}} {
		text = strings.ReplaceAll(text, pair[0], pair[1])
	}
	return text
}

func parseCard(chunk string, now time.Time) (card, bool) {
	var c card
	tier, ok1 := between(chunk, `tier-badge">`, "</span>")
	heading, ok2 := between(chunk, "<h4", "</h4>")
	_, name, ok3 := strings.Cut(heading, ">")
	length, ok4 := valueAfter(chunk, "Duration")
	track, ok5 := valueAfter(chunk, "Track")
	minutes, ok6 := duration(length)
	if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6) {
		return c, false
	}
	c = card{tier: strings.ToLower(plain(tier)), name: decode(plain(name)), track: decode(track), minutes: minutes}
	for _, rest := range strings.Split(chunk, `bg-gray-900-40">`)[1:] {
		value, _, _ := strings.Cut(rest, "</span>")
		if at, ok := moment(value, now); ok {
			c.times = append(c.times, at)
		}
	}
	slices.SortFunc(c.times, time.Time.Compare)
	c.times = slices.CompactFunc(c.times, time.Time.Equal)
	return c, c.name != "" && c.track != "" && c.tier != ""
}

func number(s string) (uint32, bool) {
	n, err := strconv.ParseUint(s, 10, 32)
	return uint32(n), err == nil
}

// duration lee «44 minutes», «1h 13 minutes» o «2 hours».
func duration(text string) (uint32, bool) {
	var total, pending uint32
	has := false
	for _, token := range strings.Fields(strings.ToLower(text)) {
		if n, ok := number(token); ok {
			pending, has = n, true
			continue
		}
		if prefix, ok := strings.CutSuffix(token, "h"); ok {
			if hours, ok := number(prefix); ok {
				total += hours * 60
				continue
			}
		}
		if has {
			if strings.HasPrefix(token, "h") {
				pending *= 60
			}
			total, has = total+pending, false
		}
	}
	return total, total > 0
}

var months = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

// moment lee «14 Oct at 8:00pm» en UTC, con el año que lo deja más cerca de now.
func moment(text string, now time.Time) (time.Time, bool) {
	words := strings.Fields(text)
	if len(words) != 4 {
		return time.Time{}, false
	}
	day, ok := number(words[0])
	month := slices.IndexFunc(months, func(m string) bool { return strings.HasPrefix(strings.ToLower(words[1]), m) }) + 1
	clock := strings.ToLower(words[3])
	digits, pm := strings.CutSuffix(clock, "pm")
	if !pm {
		var am bool
		if digits, am = strings.CutSuffix(clock, "am"); !am {
			return time.Time{}, false
		}
	}
	h, m, cut := strings.Cut(digits, ":")
	hour, ok2 := number(h)
	minute, ok3 := number(m)
	if !ok || !ok2 || !ok3 || !cut || month == 0 || minute > 59 {
		return time.Time{}, false
	}
	hour %= 12
	if pm {
		hour += 12
	}
	var best time.Time
	found := false
	for year := now.Year() - 1; year <= now.Year()+1; year++ {
		at := time.Date(year, time.Month(month), int(day), int(hour), int(minute), 0, 0, time.UTC)
		if at.Day() != int(day) || at.Month() != time.Month(month) {
			continue
		}
		if !found || at.Sub(now).Abs() < best.Sub(now).Abs() {
			best, found = at, true
		}
	}
	return best, found
}

func slug(text string) string {
	var out []rune
	for _, c := range strings.ToLower(text) {
		switch {
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
			out = append(out, c)
		case len(out) > 0 && out[len(out)-1] != '-':
			out = append(out, '-')
		}
	}
	return strings.TrimRight(string(out), "-")
}
