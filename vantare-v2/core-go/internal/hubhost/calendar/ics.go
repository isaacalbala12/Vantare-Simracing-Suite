package calendar

// Descarga RFC 5545 acotada.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/services"
)

const icsLimit = 1 << 18 // un cuarto del mensaje del Hub

var errTooLarge = &module.Error{Kind: "calendarExportTooLarge"}

// Entry es una salida de la vista previa.
type Entry struct {
	SeriesID string `json:"seriesId"`
	Start    int64  `json:"start"`
	End      int64  `json:"end"`
	Summary  string `json:"summary"`
	Track    string `json:"track"`
}

// ICSView es la exportación preparada.
type ICSView struct {
	Calendar     string  `json:"calendar"`
	PreparedHash string  `json:"preparedHash"`
	Entries      []Entry `json:"entries"`
	Total        uint32  `json:"total"`
	ValidUntil   string  `json:"validUntil"`
}

var errStamp = errors.New("calendar: fecha inválida")

func stamp(at int64) (string, error) {
	if at < 0 || at > TimestampLimit*1000 {
		return "", errStamp
	}
	return utc(at).Format("20060102T150405Z"), nil
}

var escaper = strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r", "", "\n", `\n`)

// fold parte por octetos sin romper un punto de código (RFC 5545 §3.1).
func fold(out *strings.Builder, value string) {
	length := 0
	for _, r := range value {
		if length+utf8.RuneLen(r) > 75 {
			out.WriteString("\r\n ")
			length = 1
		}
		out.WriteRune(r)
		length += utf8.RuneLen(r)
	}
	out.WriteString("\r\n")
}

func event(e *Entry, now int64, lead uint8, alarm bool) (string, error) {
	created, err1 := stamp(now)
	start, err2 := stamp(e.Start)
	end, err3 := stamp(e.End)
	if err := errors.Join(err1, err2, err3); err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString("BEGIN:VEVENT\r\n")
	fold(&out, fmt.Sprintf("UID:%s-%d@vantare", escaper.Replace(e.SeriesID), e.Start/1000))
	fmt.Fprintf(&out, "DTSTAMP:%s\r\nDTSTART:%s\r\nDTEND:%s\r\n", created, start, end)
	fold(&out, "SUMMARY:"+escaper.Replace(e.Summary))
	fold(&out, "LOCATION:"+escaper.Replace(e.Track))
	if alarm {
		out.WriteString("BEGIN:VALARM\r\nACTION:DISPLAY\r\n")
		fold(&out, "DESCRIPTION:"+escaper.Replace(e.Summary))
		fmt.Fprintf(&out, "TRIGGER:-PT%dM\r\nEND:VALARM\r\n", lead)
	}
	out.WriteString("END:VEVENT\r\n")
	return out.String(), nil
}

func (x *Series) phase(name string, fallback uint32) uint32 {
	for _, p := range x.Sessions {
		if p.Name == name {
			return p.DurationMin
		}
	}
	return fallback
}

func (x *Series) raceMinutes() uint32 {
	var race uint32
	if x.RaceDurationMin != nil {
		race = *x.RaceDurationMin
	}
	return x.phase("race", race)
}

// export escribe el calendario; errExpansion y el tamaño son el mismo fallo.
func export(p *Schedule, following []string, alerts *Alerts, scope string, alarm bool, now int64) (string, []Entry, int, error) {
	if _, err := stamp(now); err != nil {
		return "", nil, 0, module.ErrRejected
	}
	_, until, ok := p.bounds()
	if !ok {
		return "", nil, 0, module.ErrRejected
	}
	const header = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Vantare//Calendario LMU//ES\r\nCALSCALE:GREGORIAN\r\n"
	const footer = "END:VCALENDAR\r\n"
	size := len(header) + len(footer)
	type record struct {
		entry Entry
		text  string
	}
	var records []record
	for i := range p.Series {
		x := &p.Series[i]
		// Para exportar, continua es toda serie por intervalo.
		interval := x.Recurrence.Kind == "interval"
		if scope == "favs" && !slices.Contains(following, x.ID) || scope == "events" && interval {
			continue
		}
		var minutes int64
		if x.EventDurationMin != nil {
			minutes = int64(*x.EventDurationMin)
		} else {
			minutes = int64(x.phase("practice", 3)) + int64(x.phase("qualifying", 8)) + int64(x.raceMinutes())
		}
		values, err := starts(p, x, now, until)
		if err == errExpansion {
			return "", nil, 0, errTooLarge
		}
		if err != nil {
			return "", nil, 0, module.ErrRejected
		}
		circuit, _, _ := strings.Cut(x.Track, " (")
		for _, at := range values {
			if interval && causeOf(p, x, at, alerts, localZone) == noCause {
				continue
			}
			entry := Entry{x.ID, at, at + minutes*60_000, x.Name + " · " + circuit, x.Track}
			written, err := event(&entry, now, alerts.LeadMin, alarm)
			if err != nil {
				return "", nil, 0, module.ErrRejected
			}
			if size += len(written); size > icsLimit {
				return "", nil, 0, errTooLarge
			}
			records = append(records, record{entry, written})
		}
	}
	slices.SortStableFunc(records, func(a, b record) int { return cmp.Compare(a.entry.Start, b.entry.Start) })
	var out strings.Builder
	out.Grow(size)
	out.WriteString(header)
	entries := []Entry{}
	for _, r := range records {
		if len(entries) < 4 {
			entries = append(entries, r.entry)
		}
		out.WriteString(r.text)
	}
	out.WriteString(footer)
	return out.String(), entries, len(records), nil
}

func (s *store) prepareICS(scope string, alarm bool, now int64) (ICSView, error) {
	view := s.load()
	config := s.loadConfig()
	schedule := current(&view, now)
	if schedule == nil {
		return ICSView{}, errNoSchedule
	}
	check := func(state string) error {
		switch state {
		case "protected":
			return module.ErrProtected
		case "unavailable":
			return module.ErrIO
		}
		return nil
	}
	if scope == "favs" {
		if err := check(config.Documents.Following); err != nil {
			return ICSView{}, err
		}
	}
	if alarm || scope != "events" {
		if err := check(config.Documents.Alerts); err != nil {
			return ICSView{}, err
		}
	}
	calendar, entries, total, err := export(schedule, config.Following, &config.Alerts, scope, alarm, now)
	if err != nil {
		return ICSView{}, err
	}
	return ICSView{calendar, services.ContentHash([]byte(calendar)), entries, uint32(total), schedule.ValidUntil}, nil
}
