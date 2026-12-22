package calendar

// Decisión de qué avisar en el escritorio. Sin E/S.

import (
	"cmp"
	"fmt"
	"log"
	"slices"
	"strconv"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/services"
)

const (
	noticeTTL          = int64(60_000)
	noticeHistoryLimit = 16_384
	noticeBatchLimit   = 256
	noticeTestInterval = 5 * time.Second
)

var localZone = time.Local

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

// Notice es un aviso: start, week o test. Cada clase rellena sus campos.
type Notice struct {
	Kind        string  `json:"kind"`
	ID          string  `json:"id"`
	IssuedAt    int64   `json:"issuedAt"`
	ExpiresAt   int64   `json:"expiresAt"`
	Series      *string `json:"series,omitempty"`
	Track       *string `json:"track,omitempty"`
	At          *int64  `json:"at,omitempty"`
	RaceMinutes *uint32 `json:"raceMinutes,omitempty"`
	From        *int64  `json:"from,omitempty"`
	Until       *int64  `json:"until,omitempty"`
	RequestID   *uint32 `json:"requestId,omitempty"`
	Silent      bool    `json:"silent"`
}

type scheduler struct {
	since              *int64
	refreshInitialized bool
	pendingWeek        *Notice
	limitReported      bool
	lastTick           time.Time
	lastEnabled        bool
	lastWindows        *bool
	lastTrack          bool
	seen               map[string]int64
	lastTest           time.Time
	testSequence       uint64
}

func validClock(now int64) bool { return now >= 0 && now <= TimestampLimit*1000-noticeTTL }

// knownWeek es el comienzo de la última semana publicada.
func knownWeek(v *View, now int64) (week int64, ok bool) {
	for _, p := range []*Schedule{v.Official, v.Previous, v.Fallback} {
		if p == nil {
			continue
		}
		if from, valid := dateMillis(p.ValidFrom); valid && from <= now && (!ok || from > week) {
			week, ok = from, true
		}
	}
	return week, ok
}

type departure struct {
	at     int64
	series *Series
}

// due son las salidas futuras cuyo aviso toca en (since, now].
func due(p *Schedule, a *Alerts, now, since int64, inTrack bool, zone *time.Location) (out []departure) {
	lead := int64(a.LeadMin) * 60_000
	for i := range p.Series {
		x := &p.Series[i]
		values, err := starts(p, x, now, now+lead+60_000)
		if err != nil {
			continue
		}
		for _, at := range values {
			if fire := at - lead; fire <= since || fire > now {
				continue
			}
			if c := causeOf(p, x, at, a, zone); c == slotCause || c == bandCause && !inTrack {
				out = append(out, departure{at, x})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b departure) int {
		return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.series.ID, b.series.ID))
	})
	return out
}

func (s *scheduler) accept(id string, until int64) bool {
	if _, seen := s.seen[id]; seen || len(s.seen) >= noticeHistoryLimit {
		return false
	}
	if s.seen == nil {
		s.seen = map[string]int64{}
	}
	s.seen[id] = until
	return true
}

func (s *scheduler) tick(current *Schedule, a *Alerts, now int64, clock time.Time, enabled, inTrack bool, zone *time.Location) []Notice {
	changed := s.lastEnabled != enabled || s.lastTrack != inTrack
	s.lastEnabled, s.lastTrack = enabled, inTrack
	if !changed && !s.lastTick.IsZero() && clock.Sub(s.lastTick) < time.Second {
		return nil
	}
	s.lastTick = clock
	if !validClock(now) {
		s.since, s.pendingWeek = nil, nil
		return nil
	}
	for id, end := range s.seen {
		if end < now {
			delete(s.seen, id)
		}
	}
	since := s.since
	s.since = &now
	if !enabled {
		s.pendingWeek = nil
		return nil
	}
	if since == nil || *since > now || current == nil {
		return nil
	}
	if !a.Channels.Windows {
		s.pendingWeek = nil
		return nil
	}
	silent := !a.Channels.Sound || inTrack
	var out []Notice
	if week := s.pendingWeek; week != nil {
		s.pendingWeek = nil
		if from, ok := dateMillis(current.ValidFrom); a.NotifyWeek && ok && *week.From == from && week.ExpiresAt >= now {
			out = append(out, *week)
		}
	}
	limited := false
	for _, d := range due(current, a, now, *since, inTrack, zone) {
		if len(out) >= noticeBatchLimit {
			limited = true
			if !s.limitReported {
				log.Print("calendar notice: due batch limit")
			}
			break
		}
		id := services.ContentHash([]byte("calendar-start:" + d.series.ID + ":" + itoa(d.at)))
		if !s.accept(id, d.at) {
			continue
		}
		at, race := d.at, d.series.raceMinutes()
		out = append(out, Notice{Kind: "start", ID: id, IssuedAt: now, ExpiresAt: min(at, now+noticeTTL),
			Series: &d.series.Name, Track: &d.series.Track, At: &at, RaceMinutes: &race, Silent: silent})
	}
	s.limitReported = limited
	return out
}

func (s *scheduler) test(request uint32, now int64, clock time.Time, silent bool) (Notice, error) {
	if !validClock(now) {
		return Notice{}, module.ErrRejected
	}
	if !s.lastTest.IsZero() && clock.Sub(s.lastTest) < noticeTestInterval {
		return Notice{}, module.ErrBusy
	}
	s.lastTest = clock
	s.testSequence++
	id := services.ContentHash(fmt.Appendf(nil, "calendar-test:%d:%d:%d", now, request, s.testSequence))
	return Notice{Kind: "test", ID: id, IssuedAt: now, ExpiresAt: now + noticeTTL, RequestID: &request, Silent: silent}, nil
}

// observeWindows: apagar los avisos generales es un no explícito; al volver no
// se entregan los atrasados.
func (s *scheduler) observeWindows(now int64, enabled bool) {
	if enabled && s.lastWindows != nil && !*s.lastWindows {
		s.since, s.pendingWeek = &now, nil
	}
	s.lastWindows = &enabled
}
