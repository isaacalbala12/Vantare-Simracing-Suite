// Package calendar proyecta las publicaciones del calendario, guarda las
// preferencias locales, avisa de las salidas y arma lanzamientos.
package calendar

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
)

// Límites del documento.
const (
	DocumentLimit  = 64 * 1024
	SeriesLimit    = 256
	StartsLimit    = 10_000
	DateLimit      = 40
	TextLimit      = 300
	ListLimit      = 64
	MinuteLimit    = 10_080
	TimestampLimit = 253_402_300_799
	cacheLimit     = 256 * 1024
)

var weekdays = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

// Phase es una sesión de una carrera.
type Phase struct {
	Name        string `json:"name" req:""`
	DurationMin uint32 `json:"durationMin" req:""`
	Estimated   bool   `json:"estimated"`
}

// Class es una categoría admitida.
type Class struct {
	Name string `json:"name" req:""`
}

// Recurrence dice cuándo sale una serie.
type Recurrence struct {
	Kind            string   `json:"kind" req:""`
	IntervalMinutes uint32   `json:"intervalMinutes"`
	Days            []string `json:"days"`
	TimesUTC        []string `json:"timesUTC"`
}

// Series es una serie publicada.
type Series struct {
	ID                string     `json:"id" req:""`
	Name              string     `json:"name" req:""`
	Track             string     `json:"track" req:""`
	VehicleClass      string     `json:"vehicleClass" req:""`
	Classes           []Class    `json:"classes"`
	RaceDurationMin   *uint32    `json:"raceDurationMin"`
	EventDurationMin  *uint32    `json:"eventDurationMin"`
	Sessions          []Phase    `json:"sessions"`
	LicenseLabel      string     `json:"licenseLabel" req:""`
	Tier              string     `json:"tier"`
	EventKind         string     `json:"eventKind"`
	Format            string     `json:"format"`
	Setup             string     `json:"setup"`
	Assists           string     `json:"assists"`
	TyreWarmers       bool       `json:"tyreWarmers"`
	Tyres             *uint32    `json:"tyres"`
	Splits            *uint32    `json:"splits"`
	SafetyRating      string     `json:"safetyRating"`
	VeLimit           *uint32    `json:"veLimit"`
	Notes             []string   `json:"notes"`
	Source            string     `json:"source"`
	StartOffsetMinute int32      `json:"startOffsetMinute"`
	Recurrence        Recurrence `json:"recurrence" req:""`
}

// Schedule es una publicación semanal.
type Schedule struct {
	Version    uint32   `json:"version" req:""`
	Timezone   string   `json:"timezone" req:""`
	ValidFrom  string   `json:"validFrom" req:""`
	ValidUntil string   `json:"validUntil" req:""`
	Series     []Series `json:"series" req:""`
}

// View es la pantalla del Calendario.
type View struct {
	Official     *Schedule `json:"official" strict:"required"`
	Fallback     *Schedule `json:"fallback" strict:"required"`
	Previous     *Schedule `json:"previous" strict:"required"`
	Following    []string  `json:"following"`
	Utc          bool      `json:"utc"`
	Checked      int64     `json:"checked"`
	Updated      int64     `json:"updated"`
	InvalidCache bool      `json:"invalidCache"`
}

func allowed(a module.AccessView) bool { return a.Verified && !a.Blocked && a.Calendar }

func nonblank(v string) bool {
	return strings.TrimFunc(v, func(r rune) bool { return unicode.IsSpace(r) || r == 0xfeff }) != ""
}

func text(v string) bool { return len(v) <= TextLimit && !strings.ContainsFunc(v, unicode.IsControl) }

func unique(values []string, limit int) bool {
	if len(values) > limit {
		return false
	}
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		if !text(v) || !nonblank(v) || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

func digits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// dateMillis lee la forma cerrada de RFC 3339 que se admite.
func dateMillis(v string) (int64, bool) {
	if len(v) < 20 || len(v) > DateLimit || v[4] != '-' || v[7] != '-' || v[10] != 'T' || v[13] != ':' || v[16] != ':' {
		return 0, false
	}
	for _, at := range []int{0, 5, 8, 11, 14, 17} {
		end := at + 2
		if at == 0 {
			end = 4
		}
		if !digits(v[at:end]) {
			return 0, false
		}
	}
	if v[11:13] > "23" || v[14:16] > "59" || v[17:19] > "59" {
		return 0, false
	}
	zone := v[19:]
	if rest, ok := strings.CutPrefix(zone, "."); ok {
		zone = strings.TrimLeft(rest, "0123456789")
		if n := len(rest) - len(zone); n < 1 || n > 3 {
			return 0, false
		}
	}
	if zone != "Z" && !(len(zone) == 6 && (zone[0] == '+' || zone[0] == '-') && zone[3] == ':' &&
		digits(zone[1:3]) && digits(zone[4:]) && zone[1:3] <= "23" && zone[4:] <= "59") {
		return 0, false
	}
	at, err := jsonx.ParseRFC3339(v)
	if err != nil {
		return 0, false
	}
	ms := at.UnixMilli()
	return ms, ms >= 0 && ms/1000 <= TimestampLimit
}

// bounds son los límites de validez; ok false si alguno no es una fecha.
func (s *Schedule) bounds() (from, until int64, ok bool) {
	from, ok1 := dateMillis(s.ValidFrom)
	until, ok2 := dateMillis(s.ValidUntil)
	return from, until, ok1 && ok2
}

func (s *Schedule) active(now int64) bool {
	if s == nil {
		return false
	}
	from, until, ok := s.bounds()
	return ok && from <= now && now < until
}

func (s *Schedule) validFrom() int64 { from, _ := dateMillis(s.ValidFrom); return from }

func list[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

// Parse lee y valida una publicación.
func Parse(data []byte) (*Schedule, error) {
	if len(data) > DocumentLimit {
		return nil, module.ErrRejected
	}
	var s Schedule
	if shape(data, &s) != nil || !s.valid() {
		return nil, module.ErrRejected
	}
	for i := range s.Series {
		x := &s.Series[i]
		x.Classes, x.Sessions, x.Notes = list(x.Classes), list(x.Sessions), list(x.Notes)
		x.Recurrence.Days, x.Recurrence.TimesUTC = list(x.Recurrence.Days), list(x.Recurrence.TimesUTC)
	}
	return &s, nil
}

func (s *Schedule) valid() bool {
	from, until, ok := s.bounds()
	if s.Version != 1 || s.Timezone != "UTC" || !ok || from >= until || len(s.Series) == 0 || len(s.Series) > SeriesLimit {
		return false
	}
	ids := map[string]bool{}
	for i := range s.Series {
		if ids[s.Series[i].ID] || !s.Series[i].valid() {
			return false
		}
		ids[s.Series[i].ID] = true
	}
	return true
}

func clockTime(t string) bool {
	return len(t) == 5 && t[2] == ':' && digits(t[:2]) && digits(t[3:]) && t[:2] <= "23" && t[3:] <= "59"
}

func (x *Series) valid() bool {
	for _, v := range []string{x.ID, x.Name, x.Track, x.VehicleClass, x.LicenseLabel, x.Tier, x.EventKind, x.Format,
		x.Setup, x.Assists, x.SafetyRating, x.Source} {
		if !text(v) {
			return false
		}
	}
	r := &x.Recurrence
	bad := func(v string) bool { return !text(v) }
	if len(r.Days) > ListLimit || len(r.TimesUTC) > ListLimit || slices.ContainsFunc(r.Days, bad) || slices.ContainsFunc(r.TimesUTC, bad) {
		return false
	}
	switch r.Kind {
	case "interval":
		if r.IntervalMinutes < 1 || r.IntervalMinutes > MinuteLimit {
			return false
		}
	case "weekly-slots":
		if len(r.Days) == 0 || !unique(r.Days, len(weekdays)) || len(r.TimesUTC) == 0 || !unique(r.TimesUTC, ListLimit) ||
			slices.ContainsFunc(r.Days, func(d string) bool { return !slices.Contains(weekdays, d) }) ||
			slices.ContainsFunc(r.TimesUTC, func(t string) bool { return !clockTime(t) }) {
			return false
		}
	default:
		return false
	}
	for _, n := range []*uint32{x.RaceDurationMin, x.EventDurationMin, x.Tyres, x.Splits, x.VeLimit} {
		if n != nil && *n > MinuteLimit {
			return false
		}
	}
	return nonblank(x.ID) && nonblank(x.Name) && len(x.Notes) <= ListLimit && !slices.ContainsFunc(x.Notes, bad) &&
		len(x.Classes) <= ListLimit && !slices.ContainsFunc(x.Classes, func(c Class) bool { return !text(c.Name) }) &&
		len(x.Sessions) <= ListLimit &&
		!slices.ContainsFunc(x.Sessions, func(p Phase) bool { return !text(p.Name) || p.DurationMin > MinuteLimit }) &&
		x.StartOffsetMinute >= -MinuteLimit && x.StartOffsetMinute <= MinuteLimit
}

type publications struct{ official, fallback, previous *Schedule }

func newest(a, b *Schedule) *Schedule {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case a.validFrom() > b.validFrom():
		return a
	}
	return b
}

// store es el estado de los documentos del Calendario.
type store struct {
	base         string
	view         View
	disk, memory publications
	config       ConfigView
	cachedFrom   int64
	cachedUntil  int64 // 0: sin muestra
	cached       *Schedule
}

func newStore(base string) store {
	return store{base: base, view: View{Following: []string{}}, config: emptyConfig()}
}

// read devuelve nil si no existe; false si está pero no se puede leer.
func (s *store) read(name string) ([]byte, bool) {
	path := filepath.Join(s.base, name)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, true
	}
	if err == nil && info.Mode().IsRegular() {
		if data, err := files.Read(path, cacheLimit); err == nil {
			return list(data), true
		}
	}
	s.view.InvalidCache = true
	return nil, false
}

func (s *store) publication(name string, prior *Schedule) *Schedule {
	data, ok := s.read(name)
	switch {
	case !ok:
		return prior
	case data == nil:
		return nil
	}
	next, err := Parse(data)
	if err != nil {
		s.view.InvalidCache = true
		return prior
	}
	return newest(prior, next)
}

func (s *store) project() View {
	s.cachedUntil = 0
	s.view.Official = newest(s.disk.official, s.memory.official)
	s.view.Fallback = newest(s.disk.fallback, s.memory.fallback)
	s.view.Previous = newest(s.disk.previous, s.memory.previous)
	return s.view
}

// cacheCurrent evita rehacer la semana vigente en cada vuelta.
func (s *store) cacheCurrent(now int64) {
	if s.cachedUntil != 0 && now >= s.cachedFrom && now < s.cachedUntil {
		return
	}
	until := now + 1000
	for _, p := range []*Schedule{s.view.Official, s.view.Previous, s.view.Fallback} {
		if p == nil {
			continue
		}
		for _, date := range []string{p.ValidFrom, p.ValidUntil} {
			if boundary, ok := dateMillis(date); ok && boundary > now {
				until = min(until, boundary)
			}
		}
	}
	s.cached = current(&s.view, now)
	s.cachedFrom, s.cachedUntil = now, until
}

func (s *store) load() View {
	s.view.InvalidCache = false
	s.disk.official = s.publication("official-schedule.json", s.disk.official)
	s.disk.fallback = s.publication("fallback-schedule.json", s.disk.fallback)
	s.disk.previous = s.publication("official-schedule-previous.json", s.disk.previous)

	s.view.Following = []string{}
	if data, _ := s.read("calendar-following.json"); data != nil {
		if ids, ok := parseFollowing(data); ok {
			s.view.Following = ids
		} else {
			s.view.InvalidCache = true
		}
	}
	s.view.Utc = false
	if data, _ := s.read("calendar-prefs.json"); data != nil {
		var prefs prefsDocument
		if shape(data, &prefs) == nil {
			s.view.Utc = prefs.Utc
		} else {
			s.view.InvalidCache = true
		}
	}
	data, ok := s.read("calendar-stamps.json")
	switch {
	case data != nil:
		var stamps struct {
			Checked int64 `json:"checked"`
			Updated int64 `json:"updated"`
		}
		if shape(data, &stamps) == nil && stamps.Checked >= 0 && stamps.Checked <= TimestampLimit &&
			stamps.Updated >= 0 && stamps.Updated <= TimestampLimit {
			s.view.Checked, s.view.Updated = stamps.Checked, stamps.Updated
		} else {
			s.view.InvalidCache = true
		}
	case ok:
		s.view.Checked, s.view.Updated = 0, 0
	}
	return s.project()
}

// refreshed incorpora las publicaciones recién descargadas, solo en memoria.
func (s *store) refreshed(official, fallback *string) (View, error) {
	var next, extra *Schedule
	var err error
	if official != nil {
		if next, err = Parse([]byte(*official)); err != nil {
			return View{}, err
		}
	}
	if fallback != nil {
		if extra, err = Parse([]byte(*fallback)); err != nil {
			return View{}, err
		}
	}
	old := s.view.Official
	if next != nil && (old == nil || next.validFrom() >= old.validFrom()) {
		if old != nil && next.validFrom() > old.validFrom() {
			s.memory.previous = newest(s.view.Previous, old)
		}
		s.memory.official = next
	}
	s.memory.fallback = newest(s.memory.fallback, extra)
	return s.project(), nil
}
