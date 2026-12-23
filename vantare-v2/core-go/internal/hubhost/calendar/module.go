package calendar

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"vantare/core/internal/hubhost/corelink"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	official "vantare/core/internal/services/calendar"
	buildconfig "vantare/core/internal/services/config"
)

const (
	pollNormalMs = int64(15 * 60_000)
	pollMondayMs = int64(5 * 60_000)
)

// Options son las piezas que no decide este paquete.
type Options struct {
	Base   string // carpeta de datos del Calendario
	Layout string // disposición de overlays; junto a ella van los avisos
	// Launcher ejecuta los lanzamientos armados (nil: no se pueden armar).
	Launcher Launcher
	// NotificationsEnabled es el interruptor general de avisos de Ajustes (nil: sí).
	NotificationsEnabled func() bool
}

// Module atiende calendar.*.
type Module struct {
	store
	options       Options
	feed          publisher
	notices       scheduler
	noticesLoaded bool
	launch        launches
	published     *string
	// Sondeo de fondo.
	lastPoll     *int64
	attempted    time.Time
	refreshing   bool
	refreshEvent *refreshed
	// Descarga de la agenda.
	build buildconfig.BuildConfig
	http  *services.Http
}

// downloaded es lo que trae una descarga; nil es que no se pudo.
type downloaded struct{ official, fallback *string }

func (m *Module) download() corelink.Local {
	build, http := m.build, m.http
	return func(corelink.Ask) (any, error) {
		backup, err := services.ParseURL(official.RaceControlURL)
		if err != nil {
			return nil, nil
		}
		schedule, fallback, err := official.Refresh(http, build, backup, time.Now().UTC())
		if err != nil {
			return nil, nil
		}
		return downloaded{schedule, fallback}, nil
	}
}

// Close corta una descarga en curso al cerrar el Hub.
func (m *Module) Close() error {
	m.http.Close()
	return nil
}

// New crea el módulo.
func New(o Options) *Module {
	return &Module{store: newStore(o.Base), options: o, feed: publisher{layout: o.Layout},
		build: buildconfig.Load(), http: services.NewHTTP()}
}

type valueReply[T any] struct {
	Value T `json:"value"`
}

type armReply struct {
	Value  LaunchView  `json:"value"`
	Config *ConfigView `json:"config"`
}

type acceptedReply struct {
	Accepted bool `json:"accepted"`
}

type refreshed struct {
	Value View    `json:"value"`
	Error *string `json:"error" strict:"required"`
}

func (*Module) Methods() []string {
	return []string{"calendar.launchArm", "calendar.launchCancel", "calendar.noticeTest", "calendar.alertsSave",
		"calendar.icsPrepare", "calendar.icsExport", "calendar.icsReplace", "calendar.historyLoad", "calendar.configLoad",
		"calendar.utcSet", "calendar.notifyWeekSet", "calendar.followSet", "calendar.load", "calendar.refresh"}
}
func (*Module) Topics() []string { return []string{"calendarLaunch"} }

func (m *Module) notifications() bool {
	return m.options.NotificationsEnabled == nil || m.options.NotificationsEnabled()
}

type params struct {
	Profile, BaseRevision, ArmedGeneration, ArmID                   string
	Mode                                                            LaunchMode
	Alerts                                                          Alerts
	ExpectedRevision, Scope, PreparedHash, SeriesID, ConfirmationID string
	Alarm, Utc, Enabled, Followed                                   bool
}

var errParams = errors.New("calendar: petición inválida")

// decode lee la petición con los campos exactos de su método.
func decode(method string, data []byte) (p params, err error) {
	switch method {
	case "calendar.launchArm":
		var v struct {
			Profile         string     `json:"profile"`
			BaseRevision    string     `json:"baseRevision"`
			ArmedGeneration string     `json:"armedGeneration"`
			Mode            LaunchMode `json:"mode"`
		}
		err = module.Decode(data, &v, "method")
		p.Profile, p.BaseRevision, p.ArmedGeneration, p.Mode = v.Profile, v.BaseRevision, v.ArmedGeneration, v.Mode
		if err == nil && (v.Profile == "" || len(v.Profile) > profileMax || strings.ContainsRune(v.Profile, 0) ||
			!validRevision(v.BaseRevision) || !validRevision(v.ArmedGeneration) || !v.Mode.valid()) {
			err = errParams
		}
	case "calendar.launchCancel":
		var v struct {
			ArmID string `json:"armId"`
		}
		err = module.Decode(data, &v, "method")
		p.ArmID = v.ArmID
		if err == nil && !validRevision(v.ArmID) {
			err = errParams
		}
	case "calendar.alertsSave":
		var v struct {
			Alerts           json.RawMessage `json:"alerts"`
			ExpectedRevision string          `json:"expectedRevision"`
		}
		if err = module.Decode(data, &v, "method"); err == nil {
			p.ExpectedRevision = v.ExpectedRevision
			p.Alerts, err = completeAlerts(v.Alerts)
		}
	case "calendar.icsPrepare":
		var v struct {
			Scope string `json:"scope"`
			Alarm bool   `json:"alarm"`
		}
		err = module.Decode(data, &v, "method")
		p.Scope, p.Alarm = v.Scope, v.Alarm
		if err == nil && !slices.Contains([]string{"favs", "events", "all"}, v.Scope) {
			err = errParams
		}
	case "calendar.icsExport":
		var v struct {
			PreparedHash string `json:"preparedHash"`
		}
		err = module.Decode(data, &v, "method")
		p.PreparedHash = v.PreparedHash
	case "calendar.icsReplace":
		var v struct {
			ConfirmationID string `json:"confirmationId"`
			Replace        bool   `json:"replace"`
		}
		err = module.Decode(data, &v, "method")
		p.ConfirmationID = v.ConfirmationID
		if err == nil && !validRevision(v.ConfirmationID) {
			err = errParams
		}
	case "calendar.utcSet":
		var v struct {
			Utc              bool   `json:"utc"`
			ExpectedRevision string `json:"expectedRevision"`
		}
		err = module.Decode(data, &v, "method")
		p.Utc, p.ExpectedRevision = v.Utc, v.ExpectedRevision
	case "calendar.notifyWeekSet":
		var v struct {
			Enabled          bool   `json:"enabled"`
			ExpectedRevision string `json:"expectedRevision"`
		}
		err = module.Decode(data, &v, "method")
		p.Enabled, p.ExpectedRevision = v.Enabled, v.ExpectedRevision
	case "calendar.followSet":
		var v struct {
			SeriesID         string `json:"seriesId"`
			Followed         bool   `json:"followed"`
			ExpectedRevision string `json:"expectedRevision"`
		}
		err = module.Decode(data, &v, "method")
		p.SeriesID, p.Followed, p.ExpectedRevision = v.SeriesID, v.Followed, v.ExpectedRevision
	default:
		err = module.Decode(data, &struct{}{}, "method")
	}
	if err == nil && !utf8.Valid(data) {
		err = errParams
	}
	return p, err
}

func config(view ConfigView, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return valueReply[ConfigView]{view}, nil
}

// Request implementa [module.Module].
func (m *Module) Request(h module.Host, id uint32, method string, data json.RawMessage) (any, error) {
	p, err := decode(method, data)
	if err != nil {
		return nil, err
	}
	status := h.Status()
	if !allowed(status.Access) {
		return nil, module.ErrDenied
	}
	now := h.Now()
	wall := now.UnixMilli()
	switch method {
	case "calendar.launchArm":
		view, saved, err := m.arm(h, p, now)
		if err != nil {
			return nil, err
		}
		return armReply{view, saved}, m.publish(h, false)
	case "calendar.launchCancel":
		m.launch.cancel(p.ArmID)
		return valueReply[LaunchView]{m.launch.view()}, m.publish(h, false)
	case "calendar.noticeTest":
		return m.testNotice(h, id, status, now)
	case "calendar.alertsSave":
		return config(m.saveAlerts(p.Alerts, p.ExpectedRevision, wall))
	case "calendar.icsPrepare":
		view, err := m.prepareICS(p.Scope, p.Alarm, wall)
		if err != nil {
			return nil, err
		}
		return valueReply[ICSView]{view}, nil
	case "calendar.icsExport", "calendar.icsReplace":
		return nil, module.ErrUnsupported
	case "calendar.historyLoad":
		return valueReply[History]{m.history()}, nil
	case "calendar.configLoad":
		return valueReply[ConfigView]{m.loadConfig()}, nil
	case "calendar.utcSet":
		return config(m.setUtc(p.Utc, p.ExpectedRevision))
	case "calendar.notifyWeekSet":
		return config(m.setNotifyWeek(p.Enabled, p.ExpectedRevision))
	case "calendar.followSet":
		return config(m.follow(p.SeriesID, p.Followed, p.ExpectedRevision, wall))
	case "calendar.load":
		return valueReply[View]{m.load()}, nil
	}
	if m.refreshing {
		return nil, module.ErrBusy
	}
	remote := &module.Remote{Command: m.download(),
		Done: func(h module.Host, value any, err error) (any, error) {
			view, err := m.completeRefresh(h, value, err)
			if err != nil {
				return nil, err
			}
			return valueReply[View]{view}, nil
		}}
	if err := h.Ask(id, method, remote); err != nil {
		return nil, err
	}
	m.refreshing, m.lastPoll = true, &wall
	return nil, module.ErrLater
}

func (m *Module) completeRefresh(h module.Host, value any, failed error) (View, error) {
	now := h.Now().UnixMilli()
	status := h.Status()
	enabled := allowed(status.Access) && status.Rights == module.Connected && m.notifications()
	var view View
	err := failed
	switch got, ok := value.(downloaded); {
	case !allowed(status.Access):
		err = module.ErrDenied
	case failed != nil:
	case !ok:
		err = module.ErrRejected
	default:
		view, err = m.refreshNotices(got.official, got.fallback, now, enabled, status.Live)
	}
	var failure *string
	if err != nil {
		reason := "rejected"
		switch kindOf(err) {
		case "busy", "coreUnavailable", "denied":
			reason = kindOf(err)
		}
		failure = &reason
	}
	m.refreshing, m.lastPoll = false, &now
	m.refreshEvent = &refreshed{m.view, failure}
	return view, err
}

// refreshNotices incorpora lo descargado y anuncia una semana nueva una sola vez.
func (m *Module) refreshNotices(official, fallback *string, now int64, enabled, inTrack bool) (View, error) {
	m.load()
	m.loadConfig()
	m.cacheCurrent(now)
	wasCurrent := m.cached != nil
	before, known := int64(0), false
	if m.cached != nil {
		before, known = dateMillis(m.cached.ValidFrom)
	}
	if !known {
		before, known = knownWeek(&m.view, now)
	}
	onlyCurrent := func(raw *string) (*string, error) {
		if raw == nil {
			return nil, nil
		}
		p, err := Parse([]byte(*raw))
		if err != nil || !p.active(now) {
			return nil, err
		}
		return raw, nil
	}
	official, err := onlyCurrent(official)
	if err != nil {
		return View{}, err
	}
	if fallback, err = onlyCurrent(fallback); err != nil {
		return View{}, err
	}
	arrived := official != nil || fallback != nil
	view, err := m.refreshed(official, fallback)
	if err != nil {
		return View{}, err
	}
	m.cacheCurrent(now)
	announce := m.notices.refreshInitialized || wasCurrent
	m.notices.refreshInitialized = true
	a := &m.config.Alerts
	if m.cached == nil || !arrived || !announce || !enabled || !validClock(now) || m.config.Documents.Alerts != "ready" ||
		!a.NotifyWeek || !a.Channels.Windows {
		return view, nil
	}
	from, until, ok := m.cached.bounds()
	if ok && known && from > before {
		id := services.ContentHash([]byte("calendar-week:" + itoa(from)))
		if m.notices.accept(id, until) {
			m.notices.pendingWeek = &Notice{Kind: "week", ID: id, IssuedAt: now, ExpiresAt: now + noticeTTL,
				From: &from, Until: &until, Silent: !a.Channels.Sound || inTrack}
		}
	}
	return view, nil
}

func (m *Module) testNotice(h module.Host, id uint32, status module.CoreStatus, now time.Time) (any, error) {
	if status.Rights != module.Connected {
		return nil, module.ErrDenied
	}
	if !m.notifications() {
		return acceptedReply{false}, nil
	}
	switch m.loadConfig().Documents.Alerts {
	case "protected":
		return nil, module.ErrProtected
	case "unavailable":
		return nil, module.ErrCoreUnavailable
	}
	notice, err := m.notices.test(id, now.UnixMilli(), now, !m.config.Alerts.Channels.Sound || status.Live)
	if err != nil {
		return nil, err
	}
	// El aviso de muestra va antes del acuse.
	if err := h.Emit("calendarNotice", valueReply[Notice]{notice}); err != nil {
		return nil, err
	}
	return acceptedReply{true}, nil
}

func observation(h module.Host) *ipc.AccountObservation {
	switch o := h.AccountObservation().(type) {
	case ipc.AccountObservation:
		return &o
	case *ipc.AccountObservation:
		return o
	}
	return nil
}

func (m *Module) arm(h module.Host, p params, now time.Time) (LaunchView, *ConfigView, error) {
	var none LaunchView
	if (scope{status: h.Status()}).stop(p.ArmedGeneration) != "" {
		return none, nil, module.ErrDenied
	}
	observed := observation(h)
	if observed == nil {
		return none, nil, module.ErrCoreUnavailable
	}
	if string(observed.Generation) != p.ArmedGeneration || !observed.Policy.PermitsLaunch(uint64(now.UnixMilli())) {
		return none, nil, module.ErrDenied
	}
	if m.options.Launcher == nil {
		return none, nil, module.ErrUnsupported
	}
	resident := m.options.Launcher.Resident()
	switch {
	case !resident.Online || resident.Protected:
		return none, nil, module.ErrCoreUnavailable
	case !checkedLaunch(resident.Execution):
		return none, nil, module.ErrUnsupported
	case resident.Running:
		return none, nil, module.ErrBusy
	}
	profile, err := m.options.Launcher.Profile(p.Profile, p.BaseRevision)
	if err != nil {
		return none, nil, err
	}
	if profile.Empty {
		return none, nil, module.ErrDenied
	}
	armID, err := services.RandomID()
	if err != nil {
		return none, nil, module.ErrIO
	}
	plan := Plan{armID, p.Profile, profile.Name, profile.DecisionRequired, p.Mode}
	b, err := newBinding(plan, p.BaseRevision, p.ArmedGeneration, string(resident.Execution.Instance), clockOf(now))
	if err != nil {
		return none, nil, err
	}
	saved, err := m.prepareLaunch(&p.Mode, now.UnixMilli())
	if err != nil {
		return none, nil, err
	}
	m.launch.install(b, clockOf(now))
	return m.launch.view(), saved, nil
}

// publish manda la vista de lanzamientos si ha cambiado.
func (m *Module) publish(h module.Host, force bool) error {
	if !h.Subscribed("calendarLaunch") {
		return nil
	}
	view := m.launch.view()
	raw, err := json.Marshal(view)
	if err != nil {
		return err
	}
	text := string(raw)
	if !force && m.published != nil && *m.published == text {
		return nil
	}
	m.published = &text
	return h.Emit("calendarLaunch", valueReply[LaunchView]{view})
}

// Subscribe implementa [module.Subscriber].
func (m *Module) Subscribe(h module.Host, _ string) error { return m.publish(h, true) }

// Closing desarma antes de cerrar.
func (m *Module) Closing(h module.Host) error {
	m.launch.stopAll("hubClosed")
	return m.publish(h, false)
}

func (m *Module) tickLaunch(h module.Host, now time.Time) error {
	if !m.launch.active() || m.options.Launcher == nil {
		return m.publish(h, false)
	}
	if m.launch.residentAt.IsZero() || now.Sub(m.launch.residentAt) >= 500*time.Millisecond {
		m.launch.resident, m.launch.residentAt = m.options.Launcher.Resident(), now
	}
	in := inputs{scope: scope{status: h.Status()}, resident: m.launch.resident, alertsReady: true}
	if m.launch.automatic != nil {
		in.alertsReady, in.autoEnabled, in.candidates = m.launchSources(now.UnixMilli())
	}
	if f := m.launch.step(in, clockOf(now)); f != nil {
		request, err := "", m.launchTarget(f.series, f.at, now.UnixMilli(), false)
		if err == nil {
			observed := observation(h)
			switch {
			case observed == nil:
				err = module.ErrCoreUnavailable
			case string(observed.Generation) != f.binding.generation || !observed.Policy.PermitsLaunch(uint64(now.UnixMilli())):
				err = module.ErrDenied
			default:
				request, err = m.options.Launcher.Launch(f.binding.generation, f.binding.plan.Profile, f.binding.revision, f.binding.instance)
			}
		}
		m.launch.sent(*f, request, err, &in.resident, now)
	}
	return m.publish(h, false)
}

func (m *Module) pollDue(now int64) bool {
	if now < 0 || now > TimestampLimit*1000 {
		return false
	}
	interval := pollNormalMs
	if date := utc(now); date.Weekday() == time.Monday && date.Hour() < 12 {
		interval = pollMondayMs
	}
	last := m.view.Checked * 1000
	if m.lastPoll != nil {
		last = *m.lastPoll
	}
	return last == 0 || last > now || now-last >= interval
}

// Tick publica los avisos de pista, lanza lo armado, sondea y avisa.
func (m *Module) Tick(h module.Host) error {
	now := h.Now()
	wall := now.UnixMilli()
	status := h.Status()
	enabled := allowed(status.Access) && status.Rights == module.Connected
	m.tickFeed(&m.feed, now, enabled, status.Live)
	if err := m.tickLaunch(h, now); err != nil {
		return err
	}
	if enabled && status.Services == module.Connected && !m.refreshing && m.pollDue(wall) &&
		(m.attempted.IsZero() || now.Sub(m.attempted) >= time.Second) {
		m.attempted = now
		err := h.Background(m.download(),
			func(h module.Host, value any, err error) error {
				// El fallo viaja en el evento; no cierra la sesión.
				_, _ = m.completeRefresh(h, value, err)
				return nil
			})
		if err == nil {
			m.refreshing, m.lastPoll = true, &wall
		}
	}
	if event := m.refreshEvent; event != nil {
		m.refreshEvent = nil
		if enabled {
			if err := h.Emit("calendarRefreshed", *event); err != nil {
				return err
			}
		}
	}
	windows := m.notifications()
	m.notices.observeWindows(wall, windows)
	if enabled && windows && !m.noticesLoaded {
		m.load()
		m.loadConfig()
		m.noticesLoaded = true
	}
	safe := enabled && windows && m.config.Documents.Alerts == "ready"
	m.cacheCurrent(wall)
	for _, notice := range m.notices.tick(m.cached, &m.config.Alerts, wall, now, safe, status.Live, localZone) {
		if err := h.Emit("calendarNotice", valueReply[Notice]{notice}); err != nil {
			return err
		}
	}
	return nil
}
