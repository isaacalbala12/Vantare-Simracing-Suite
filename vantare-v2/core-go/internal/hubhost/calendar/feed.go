package calendar

// Aviso para los overlays, publicado por la vuelta del puente.

import (
	"cmp"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
)

const (
	feedLimit   = 65_536
	eventsLimit = 256
)

var (
	errFeedSource = errorString("calendar: agenda o límite")
	errFeedFile   = errorString("calendar: archivo de avisos")
)

type errorString string

func (e errorString) Error() string { return string(e) }

func buildFeed(current *Schedule, alerts *Alerts, now int64, enabled, inTrack bool) (ipc.SessionAlertsFeed, error) {
	feed := ipc.SessionAlertsFeed{Version: 1, UpdatedAtMs: uint64(max(now, 0)), Events: []ipc.SessionAlertsEvent{}}
	if now < 0 {
		return feed, errFeedSource
	}
	if !enabled || !alerts.Channels.InTrack || current == nil {
		return feed, nil
	}
	for i := range current.Series {
		x := &current.Series[i]
		values, err := starts(current, x, now-2000, now+61*minute)
		if err != nil {
			return feed, errFeedSource
		}
		for _, at := range values {
			switch causeOf(current, x, at, alerts, localZone) {
			case noCause:
				continue
			case bandCause:
				if inTrack {
					continue
				}
			}
			feed.Events = append(feed.Events, ipc.SessionAlertsEvent{ID: x.ID + ":" + itoa(at/1000),
				Label: x.Name + " · " + x.Track, StartsAtMs: uint64(at)})
			if len(feed.Events) > eventsLimit {
				return feed, errFeedSource
			}
		}
	}
	slices.SortStableFunc(feed.Events, func(a, b ipc.SessionAlertsEvent) int { return cmp.Compare(a.StartsAtMs, b.StartsAtMs) })
	return feed, nil
}

// publishFeed escribe junto a la disposición; sin cambios, como mucho cada 5 s.
func publishFeed(layout string, feed ipc.SessionAlertsFeed) error {
	path := filepath.Join(filepath.Dir(layout), ipc.SessionAlertsFile)
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() || err != nil && !os.IsNotExist(err) {
		return errFeedFile
	}
	old, err := files.ReadOptional(path, feedLimit)
	if err != nil {
		return errFeedFile
	}
	var previous ipc.SessionAlertsFeed
	known := old != nil && json.Unmarshal(old, &previous) == nil
	if len(feed.Events) == 0 && (len(old) == 0 || known && len(previous.Events) == 0) {
		return nil
	}
	if known && previous.Version == feed.Version && slices.Equal(previous.Events, feed.Events) &&
		feed.UpdatedAtMs >= previous.UpdatedAtMs && feed.UpdatedAtMs-previous.UpdatedAtMs < 5000 {
		return nil
	}
	data, err := jsonx.Marshal(feed)
	if err != nil || len(data) > feedLimit {
		return errFeedSource
	}
	if files.Save(path, data, files.Observed(old), files.Options{Limit: feedLimit}) != nil {
		return errFeedFile
	}
	return nil
}

var feedSources = []string{"official-schedule.json", "fallback-schedule.json", "official-schedule-previous.json",
	"calendar-stamps.json", followingFile, prefsFile, alertsFile}

type fileMark struct {
	size, modified int64
	present, plain bool
}

type publisher struct {
	layout          string
	lastTick        time.Time
	enabled, inside bool
	observed        []fileMark
	lastError       error
}

func (s *store) marks() []fileMark {
	out := make([]fileMark, len(feedSources))
	for i, name := range feedSources {
		if info, err := os.Lstat(filepath.Join(s.base, name)); err == nil {
			out[i] = fileMark{info.Size(), info.ModTime().UnixNano(), true, info.Mode().IsRegular()}
		}
	}
	return out
}

// tickFeed publica como mucho una vez por segundo salvo que cambie el contexto.
func (s *store) tickFeed(p *publisher, now time.Time, enabled, inTrack bool) {
	if p.layout == "" {
		return
	}
	if p.enabled == enabled && p.inside == inTrack && !p.lastTick.IsZero() && now.Sub(p.lastTick) < time.Second {
		return
	}
	p.lastTick, p.enabled, p.inside = now, enabled, inTrack
	wall := now.UnixMilli()
	if enabled {
		if next := s.marks(); !slices.Equal(p.observed, next) {
			s.load()
			s.loadConfig()
			p.observed = next
		}
	}
	safe := enabled && s.config.Documents.Alerts == "ready"
	s.cacheCurrent(wall)
	feed, err := buildFeed(s.cached, &s.config.Alerts, wall, safe, inTrack)
	if err == nil {
		err = publishFeed(p.layout, feed)
	}
	if err != nil {
		if err == error(errFeedSource) {
			// Con una fuente mala no se dejan avisos viejos.
			if empty, emptyErr := buildFeed(nil, &s.config.Alerts, max(wall, 0), false, inTrack); emptyErr == nil {
				_ = publishFeed(p.layout, empty)
			}
		}
		if p.lastError != err {
			log.Printf("calendar feed: %v", err)
		}
		p.lastError = err
	} else if p.lastError != nil {
		p.lastError = nil
		log.Print("calendar feed: recovered")
	}
}
