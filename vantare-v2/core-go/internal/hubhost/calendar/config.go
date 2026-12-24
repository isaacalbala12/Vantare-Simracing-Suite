package calendar

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

const (
	configLimit    = 256 * 1024
	revisionLength = 64
	bandsLimit     = 64
	dayMinutes     = 1440
	slotsLimit     = 512
)

var alertLeads = []uint8{5, 10, 15, 30}

func closed(data []byte, v *string, values ...string) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil || !slices.Contains(values, s) {
		return errShape
	}
	*v = s
	return nil
}

// Days: all, weekdays o weekend.
type Days string

// BandMode: each o first.
type BandMode string

func (d *Days) UnmarshalJSON(data []byte) error {
	return closed(data, (*string)(d), "all", "weekdays", "weekend")
}
func (m *BandMode) UnmarshalJSON(data []byte) error {
	return closed(data, (*string)(m), "each", "first")
}

// Band es una franja horaria de aviso de una serie continua.
type Band struct {
	SeriesID string   `json:"seriesId"`
	From     uint16   `json:"from"`
	To       uint16   `json:"to"`
	Days     Days     `json:"days" strict:"default"`
	Mode     BandMode `json:"mode" strict:"default"`
}

func (b *Band) UnmarshalJSON(data []byte) error {
	type wire Band
	*b = Band{Days: "all", Mode: "each"}
	return strict.Unmarshal(data, (*wire)(b))
}

// Slot es una salida concreta marcada (segundos Unix).
type Slot struct {
	SeriesID string `json:"seriesId"`
	At       int64  `json:"at"`
}

// Channels son las vías de aviso.
type Channels struct {
	Windows bool `json:"windows"`
	InTrack bool `json:"inTrack"`
	Sound   bool `json:"sound"`
}

// Alerts son las preferencias de aviso.
type Alerts struct {
	LeadMin    uint8    `json:"leadMin" strict:"default"`
	Bands      []Band   `json:"bands" strict:"default"`
	Slots      []Slot   `json:"slots" strict:"default"`
	Channels   Channels `json:"channels" strict:"default"`
	AutoLaunch bool     `json:"autoLaunch" strict:"default"`
	NotifyWeek bool     `json:"notifyWeek" strict:"default"`
}

func defaultAlerts() Alerts {
	return Alerts{LeadMin: 10, Bands: []Band{}, Slots: []Slot{}, Channels: Channels{Windows: true, InTrack: true}, NotifyWeek: true}
}

func (a *Alerts) UnmarshalJSON(data []byte) error {
	type wire Alerts
	*a = defaultAlerts()
	return strict.Unmarshal(data, (*wire)(a))
}

// validRead es lo que se admite de un documento ya guardado.
func (a *Alerts) validRead() bool {
	return slices.Contains(alertLeads, a.LeadMin) && len(a.Bands) <= bandsLimit && len(a.Slots) <= slotsLimit &&
		!slices.ContainsFunc(a.Bands, func(b Band) bool { return b.From >= b.To || b.To > dayMinutes })
}

// valid es lo que se admite al guardar.
func (a *Alerts) valid() bool {
	if !a.validRead() {
		return false
	}
	series := map[string]bool{}
	for _, b := range a.Bands {
		if !text(b.SeriesID) || !nonblank(b.SeriesID) || series[b.SeriesID] {
			return false
		}
		series[b.SeriesID] = true
	}
	seen := map[Slot]bool{}
	for _, s := range a.Slots {
		if !text(s.SeriesID) || !nonblank(s.SeriesID) || s.At < 0 || s.At > TimestampLimit || seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}

func (a *Alerts) equal(b *Alerts) bool {
	return a.LeadMin == b.LeadMin && a.Channels == b.Channels && a.AutoLaunch == b.AutoLaunch && a.NotifyWeek == b.NotifyWeek &&
		slices.Equal(a.Bands, b.Bands) && slices.Equal(a.Slots, b.Slots)
}

func (a *Alerts) requiresSchedule(band Band) bool {
	return !slices.ContainsFunc(a.Bands, func(old Band) bool { return old.SeriesID == band.SeriesID })
}

// completeAlerts: el puente exige todos los campos, aunque el disco tenga defectos.
func completeAlerts(data []byte) (Alerts, error) {
	exact := func(v any, keys ...string) bool {
		o, ok := v.(map[string]any)
		if !ok || len(o) != len(keys) {
			return false
		}
		return !slices.ContainsFunc(keys, func(k string) bool { _, present := o[k]; return !present })
	}
	all := func(v any, keys ...string) bool {
		list, ok := v.([]any)
		return ok && !slices.ContainsFunc(list, func(e any) bool { return !exact(e, keys...) })
	}
	var tree map[string]any
	var out Alerts
	if json.Unmarshal(data, &tree) != nil ||
		!exact(map[string]any(tree), "leadMin", "bands", "slots", "channels", "autoLaunch", "notifyWeek") ||
		!exact(tree["channels"], "windows", "inTrack", "sound") ||
		!all(tree["bands"], "seriesId", "from", "to", "days", "mode") || !all(tree["slots"], "seriesId", "at") {
		return out, errShape
	}
	return out, strict.Unmarshal(data, &out)
}

// DocumentStates: ready, protected o unavailable por documento.
type DocumentStates struct {
	Prefs     string `json:"prefs"`
	Following string `json:"following"`
	Alerts    string `json:"alerts"`
}

// ConfigView son las preferencias con sus revisiones.
type ConfigView struct {
	Utc               bool           `json:"utc"`
	PrefsRevision     *string        `json:"prefsRevision" strict:"required"`
	Following         []string       `json:"following"`
	FollowingRevision *string        `json:"followingRevision" strict:"required"`
	Alerts            Alerts         `json:"alerts"`
	AlertsRevision    *string        `json:"alertsRevision" strict:"required"`
	Documents         DocumentStates `json:"documents"`
}

func emptyConfig() ConfigView {
	return ConfigView{Following: []string{}, Alerts: defaultAlerts(),
		Documents: DocumentStates{"unavailable", "unavailable", "unavailable"}}
}

type prefsDocument struct {
	Utc bool `json:"utc"`
}

func parseFollowing(data []byte) ([]string, bool) {
	var doc struct {
		SeriesIDs []string `json:"seriesIds"`
	}
	if strict.Unmarshal(data, &doc) != nil || !unique(doc.SeriesIDs, SeriesLimit) {
		return nil, false
	}
	return list(doc.SeriesIDs), true
}

const (
	prefsFile     = "calendar-prefs.json"
	followingFile = "calendar-following.json"
	alertsFile    = "calendar-alerts.json"
)

func revision(data []byte) string {
	flag := byte(0)
	if data != nil {
		flag = 1
	}
	return services.ContentHash(append([]byte{flag}, data...))
}

func validRevision(v string) bool {
	return len(v) == revisionLength && strings.Trim(v, "0123456789abcdef") == ""
}

// document es un archivo observado: sus bytes son la condición del guardado.
type document struct {
	value     map[string]any // conserva los campos ajenos de las preferencias
	data      []byte         // nil: no existe
	revision  string
	utc       bool
	following []string
	alerts    Alerts
}

func tree(data []byte) (map[string]any, bool) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v map[string]any
	ok := d.Decode(&v) == nil && v != nil
	return v, ok && !d.More()
}

func parseDocument(name string, data []byte) (*document, error) {
	doc := &document{data: data, revision: revision(data), following: []string{}, alerts: defaultAlerts()}
	if data == nil {
		switch name {
		case prefsFile:
			doc.value = map[string]any{"utc": false}
		case followingFile:
			doc.value = map[string]any{"seriesIds": []any{}}
		default:
			doc.value, _ = object(defaultAlerts())
		}
		return doc, nil
	}
	value, ok := tree(data)
	if !ok || !json.Valid(data) {
		return nil, module.ErrProtected
	}
	doc.value = value
	switch name {
	case prefsFile:
		var prefs prefsDocument
		ok = shape(data, &prefs) == nil
		doc.utc = prefs.Utc
	case followingFile:
		doc.following, ok = parseFollowing(data)
	default:
		ok = strict.Unmarshal(data, &doc.alerts) == nil && doc.alerts.validRead()
		doc.alerts.Bands, doc.alerts.Slots = list(doc.alerts.Bands), list(doc.alerts.Slots)
	}
	if !ok {
		return nil, module.ErrProtected
	}
	return doc, nil
}

func object(v any) (map[string]any, bool) {
	raw, err := jsonx.Marshal(v)
	if err != nil {
		return nil, false
	}
	return tree(raw)
}

func (c *ConfigView) observe(name string, doc *document) {
	switch name {
	case prefsFile:
		c.Utc, c.PrefsRevision, c.Documents.Prefs = doc.utc, &doc.revision, "ready"
	case followingFile:
		c.Following, c.FollowingRevision, c.Documents.Following = doc.following, &doc.revision, "ready"
	default:
		c.Alerts, c.AlertsRevision, c.Documents.Alerts = doc.alerts, &doc.revision, "ready"
	}
}

func (s *store) document(name string) (*document, error) {
	path := filepath.Join(s.base, name)
	info, err := os.Lstat(path)
	switch {
	case err == nil && !info.Mode().IsRegular():
		return nil, module.ErrProtected
	case err != nil && !os.IsNotExist(err):
		return nil, module.ErrIO
	}
	data, err := files.ReadOptional(path, configLimit)
	if err != nil {
		if files.KindOf(err) == files.InvalidInput {
			return nil, module.ErrProtected
		}
		return nil, module.ErrIO
	}
	return parseDocument(name, data)
}

func (s *store) loadConfig() ConfigView {
	view := emptyConfig()
	for _, name := range []string{prefsFile, followingFile, alertsFile} {
		doc, err := s.document(name)
		if err == nil {
			view.observe(name, doc)
			continue
		}
		state := "unavailable"
		if errors.Is(err, module.ErrProtected) {
			state = "protected"
		}
		switch name {
		case prefsFile:
			view.Documents.Prefs = state
		case followingFile:
			view.Documents.Following = state
		default:
			view.Documents.Alerts = state
		}
	}
	s.config = view
	return view
}

type conflictData struct {
	Current ConfigView `json:"current"`
}

func (s *store) conflict() error {
	return &module.Error{Kind: "calendarConflict", Data: conflictData{s.loadConfig()}}
}

func (s *store) observed(name, expected string) (*document, error) {
	if !validRevision(expected) {
		return nil, module.ErrRejected
	}
	doc, err := s.document(name)
	if err != nil {
		return nil, err
	}
	if doc.revision != expected {
		return nil, s.conflict()
	}
	return doc, nil
}

func (s *store) unchanged(name string, doc *document) (ConfigView, error) {
	s.config.observe(name, doc)
	return s.config, nil
}

// write guarda solo si el archivo sigue como se observó.
func (s *store) write(name string, doc *document, value map[string]any) (ConfigView, error) {
	raw, err := jsonx.Marshal(value)
	var pretty bytes.Buffer
	if err != nil || json.Indent(&pretty, raw, "", "  ") != nil {
		return ConfigView{}, module.ErrRejected
	}
	data := pretty.Bytes()
	saved, err := parseDocument(name, data)
	if err != nil {
		return ConfigView{}, err
	}
	next := s.config
	next.observe(name, saved)
	if os.MkdirAll(s.base, 0o700) != nil {
		return ConfigView{}, module.ErrIO
	}
	err = files.Save(filepath.Join(s.base, name), data, files.Observed(doc.data), files.Options{Limit: configLimit})
	if err != nil {
		switch files.KindOf(err) {
		case files.Conflict:
			return ConfigView{}, s.conflict()
		case files.Busy:
			return ConfigView{}, module.ErrBusy
		case files.InvalidInput:
			return ConfigView{}, module.ErrRejected
		}
		return ConfigView{}, module.ErrIO
	}
	s.config = next
	return next, nil
}

func (s *store) setUtc(value bool, expected string) (ConfigView, error) {
	doc, err := s.observed(prefsFile, expected)
	if err != nil {
		return ConfigView{}, err
	}
	var out ConfigView
	if doc.utc == value {
		out, err = s.unchanged(prefsFile, doc)
	} else {
		doc.value["utc"] = value
		out, err = s.write(prefsFile, doc, doc.value)
	}
	if err == nil {
		s.view.Utc = out.Utc
	}
	return out, err
}

func (s *store) setNotifyWeek(value bool, expected string) (ConfigView, error) {
	doc, err := s.observed(alertsFile, expected)
	if err != nil {
		return ConfigView{}, err
	}
	if doc.alerts.NotifyWeek == value {
		return s.unchanged(alertsFile, doc)
	}
	doc.value["notifyWeek"] = value
	return s.write(alertsFile, doc, doc.value)
}

var errNoSchedule = &module.Error{Kind: "calendarScheduleUnavailable"}

func (s *store) activeSchedules(now int64) (out []*Schedule) {
	for _, p := range []*Schedule{s.view.Official, s.view.Fallback} {
		if p.active(now) {
			out = append(out, p)
		}
	}
	return out
}

func (s *store) follow(id string, followed bool, expected string, now int64) (ConfigView, error) {
	if !nonblank(id) || !text(id) {
		return ConfigView{}, module.ErrRejected
	}
	doc, err := s.observed(followingFile, expected)
	if err != nil {
		return ConfigView{}, err
	}
	ids := slices.Clone(doc.following)
	var out ConfigView
	switch {
	case slices.Contains(ids, id) == followed:
		out, err = s.unchanged(followingFile, doc)
	case followed:
		active := s.activeSchedules(now)
		if len(active) == 0 {
			return ConfigView{}, errNoSchedule
		}
		known := slices.ContainsFunc(active, func(p *Schedule) bool {
			return slices.ContainsFunc(p.Series, func(x Series) bool { return x.ID == id })
		})
		if !known || len(ids) == SeriesLimit {
			return ConfigView{}, module.ErrRejected
		}
		doc.value["seriesIds"] = append(ids, id)
		out, err = s.write(followingFile, doc, doc.value)
	default:
		doc.value["seriesIds"] = list(slices.DeleteFunc(ids, func(v string) bool { return v == id }))
		out, err = s.write(followingFile, doc, doc.value)
	}
	if err == nil {
		s.view.Following = out.Following
	}
	return out, err
}

// occurrence: la misma rejilla UTC que starts, sin expandirla. at en segundos.
func occurrence(p *Schedule, x *Series, at int64) bool {
	from, until, ok := p.bounds()
	if !ok || at < from/1000 || at >= until/1000 || at%60 != 0 {
		return false
	}
	r := &x.Recurrence
	if r.Kind == "interval" {
		every := int64(r.IntervalMinutes)
		return every > 0 && floorMod(at-origin/1000-floorMod(int64(x.StartOffsetMinute), every)*60, every*60) == 0
	}
	date := utc(at * 1000)
	return r.Kind == "weekly-slots" && slices.Contains(r.Days, weekdays[weekday(date)]) &&
		slices.Contains(r.TimesUTC, date.Format("15:04"))
}

// validateChanges: lo nuevo debe existir en una semana vigente.
func (s *store) validateChanges(old, next *Alerts, now int64) error {
	active := s.activeSchedules(now)
	require := func(match func(p *Schedule, x *Series) bool) error {
		if len(active) == 0 {
			return errNoSchedule
		}
		for _, p := range active {
			for i := range p.Series {
				if match(p, &p.Series[i]) {
					return nil
				}
			}
		}
		return module.ErrRejected
	}
	for _, band := range next.Bands {
		if old.requiresSchedule(band) {
			if err := require(func(_ *Schedule, x *Series) bool { return x.ID == band.SeriesID && x.daily() }); err != nil {
				return err
			}
		}
	}
	for _, slot := range next.Slots {
		if slices.Contains(old.Slots, slot) {
			continue
		}
		if slot.At*1000 < now {
			return module.ErrRejected
		}
		if err := require(func(p *Schedule, x *Series) bool {
			return x.ID == slot.SeriesID && !x.daily() && occurrence(p, x, slot.At)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) saveAlerts(next Alerts, expected string, now int64) (ConfigView, error) {
	if !next.valid() {
		return ConfigView{}, module.ErrRejected
	}
	doc, err := s.observed(alertsFile, expected)
	if err != nil {
		return ConfigView{}, err
	}
	if doc.alerts.equal(&next) {
		return s.unchanged(alertsFile, doc)
	}
	// Un valor heredado se conserva o se apaga; guardar nunca arma un lanzamiento.
	if next.AutoLaunch && !doc.alerts.AutoLaunch {
		return ConfigView{}, module.ErrRejected
	}
	if err := s.validateChanges(&doc.alerts, &next, now); err != nil {
		return ConfigView{}, err
	}
	value, ok := object(next)
	if !ok {
		return ConfigView{}, module.ErrRejected
	}
	return s.write(alertsFile, doc, value)
}

func (s *store) armAutoLaunch(expected string) (ConfigView, error) {
	doc, err := s.observed(alertsFile, expected)
	if err != nil {
		return ConfigView{}, err
	}
	if !doc.alerts.valid() {
		return ConfigView{}, module.ErrRejected
	}
	if doc.alerts.AutoLaunch {
		return s.unchanged(alertsFile, doc)
	}
	doc.value["autoLaunch"] = true
	return s.write(alertsFile, doc, doc.value)
}
