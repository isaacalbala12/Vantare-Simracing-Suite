package calendar

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	minute = int64(60_000)
	day    = int64(86_400_000)
	// origin es 0001-01-01 UTC en ms, el origen de la rejilla.
	origin = int64(-62_135_596_800_000)
)

var (
	errAgenda    = errors.New("calendar: agenda inválida")
	errExpansion = errors.New("calendar: demasiadas salidas")
)

const (
	noCause = iota
	bandCause
	slotCause
)

func (x *Series) weeklyKind() bool { return x.EventKind == "weekly" || x.EventKind == "special" }

// daily: series de salida continua, avisadas por franja.
func (x *Series) daily() bool { return x.Recurrence.Kind == "interval" && !x.weeklyKind() }

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

func floorMod(a, b int64) int64 { return a - floorDiv(a, b)*b }

func utc(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

func weekday(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

// starts son las salidas en [from, until) dentro de la validez.
func starts(s *Schedule, x *Series, from, until int64) ([]int64, error) {
	validFrom, validUntil, ok := s.bounds()
	if !ok {
		return nil, errAgenda
	}
	from, until = max(from, validFrom), min(until, validUntil)
	if until <= from {
		return nil, nil
	}
	var out []int64
	switch r := &x.Recurrence; r.Kind {
	case "interval":
		every := int64(r.IntervalMinutes) * minute
		if every <= 0 {
			return nil, errAgenda
		}
		base := origin + floorMod(int64(x.StartOffsetMinute), int64(r.IntervalMinutes))*minute
		at := base + floorDiv(from-base, every)*every
		if at < from {
			at += every
		}
		for ; at < until; at += every {
			if out = append(out, at); len(out) > StartsLimit {
				return nil, errExpansion
			}
		}
	case "weekly-slots":
		for date := floorDiv(from, day) * day; date < until; date += day {
			if !slices.Contains(r.Days, weekdays[weekday(utc(date))]) {
				continue
			}
			for _, value := range r.TimesUTC {
				h, m, ok := strings.Cut(value, ":")
				hour, err1 := strconv.Atoi(h)
				mins, err2 := strconv.Atoi(m)
				if !ok || err1 != nil || err2 != nil || hour < 0 || hour > 23 || mins < 0 || mins > 59 {
					return nil, errAgenda
				}
				if at := date + int64(hour*60+mins)*minute; at >= from && at < until {
					if out = append(out, at); len(out) > StartsLimit {
						return nil, errExpansion
					}
				}
			}
		}
	default:
		return nil, errAgenda
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// causeOf dice por qué una salida merece aviso, con las franjas en hora de zone.
func causeOf(s *Schedule, x *Series, at int64, alerts *Alerts, zone *time.Location) int {
	if !x.daily() {
		if slices.ContainsFunc(alerts.Slots, func(slot Slot) bool { return slot.SeriesID == x.ID && slot.At*1000 == at && slot.At <= TimestampLimit }) {
			return slotCause
		}
		return noCause
	}
	i := slices.IndexFunc(alerts.Bands, func(b Band) bool { return b.SeriesID == x.ID })
	if i < 0 {
		return noCause
	}
	band := &alerts.Bands[i]
	local := time.UnixMilli(at).In(zone)
	mins := local.Hour()*60 + local.Minute()
	weekend := weekday(local) >= 5
	if mins < int(band.From) || mins >= int(band.To) || band.Days == "weekdays" && weekend || band.Days == "weekend" && !weekend {
		return noCause
	}
	if band.Mode == "first" {
		// Minutos transcurridos desde la medianoche local, también con cambio de hora.
		midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, zone).UnixMilli()
		from := midnight + int64(band.From)*minute
		values, err := starts(s, x, from, from+int64(band.To-band.From)*minute)
		if err != nil || len(values) == 0 || values[0] != at {
			return noCause
		}
	}
	return bandCause
}

// normalized deja solo letras y números ASCII, en minúsculas.
func normalized(v string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		}
		return -1
	}, v)
}

// current es la semana vigente: la oficial completada con las series propias del respaldo.
func current(v *View, now int64) *Schedule {
	var official, fallback *Schedule
	if v.Official.active(now) {
		official = v.Official
	}
	if v.Fallback.active(now) {
		fallback = v.Fallback
	}
	source := official
	if source == nil {
		source = fallback
	}
	if source == nil {
		return nil
	}
	result := *source
	result.Series = slices.Clone(source.Series)
	if official == nil || fallback == nil {
		return &result
	}
	for _, x := range fallback.Series {
		if len(result.Series) == SeriesLimit {
			break
		}
		if slices.ContainsFunc(result.Series, func(old Series) bool { return old.ID == x.ID || normalized(old.Name) == normalized(x.Name) }) {
			continue
		}
		x.Source = "racecontrol"
		result.Series = append(result.Series, x)
	}
	return &result
}
