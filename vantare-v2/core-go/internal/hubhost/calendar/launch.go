package calendar

// Intenciones de lanzamiento, sin guardar nada: el Calendario decide cuándo y
// el residente ejecuta y da los resultados.

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

const (
	leadMs      = int64(180_000)
	receiptWait = 5 * time.Second
	clockSkewMs = int64(5000)
	maxFutureMs = int64(8 * 86_400_000)
	profileMax  = 256
)

// LaunchMode: once (seriesId, startAt) o alerts (expectedRevision).
type LaunchMode struct {
	Kind             string  `json:"kind"`
	SeriesID         *string `json:"seriesId,omitempty"`
	StartAt          *int64  `json:"startAt,omitempty"`
	ExpectedRevision *string `json:"expectedRevision,omitempty"`
}

func (m *LaunchMode) valid() bool {
	switch m.Kind {
	case "once":
		return m.ExpectedRevision == nil && m.SeriesID != nil && text(*m.SeriesID) && nonblank(*m.SeriesID) &&
			m.StartAt != nil && *m.StartAt >= 0 && *m.StartAt <= TimestampLimit*1000
	case "alerts":
		return m.SeriesID == nil && m.StartAt == nil && m.ExpectedRevision != nil && validRevision(*m.ExpectedRevision)
	}
	return false
}

// Plan es una intención armada.
type Plan struct {
	ArmID            string     `json:"armId"`
	Profile          string     `json:"profile"`
	ProfileName      string     `json:"profileName"`
	DecisionRequired bool       `json:"decisionRequired"`
	Mode             LaunchMode `json:"mode"`
}

// Progress: queued, running, finished, rejected, notSent o unknown.
type Progress struct {
	Kind    string            `json:"kind"`
	Request json.RawMessage   `json:"request,omitempty"`
	Run     *string           `json:"run,omitempty"`
	Outcome *ipc.ChainOutcome `json:"outcome,omitempty"`
	Reason  *string           `json:"reason,omitempty"`
}

// Attempt es el último lanzamiento intentado.
type Attempt struct {
	ArmID       string   `json:"armId"`
	ProfileName string   `json:"profileName"`
	SeriesID    string   `json:"seriesId"`
	StartAt     int64    `json:"startAt"`
	Progress    Progress `json:"progress"`
}

// Change dice por qué se desarmó un plan.
type Change struct {
	Plan   Plan   `json:"plan"`
	Reason string `json:"reason"`
}

// LaunchView es lo que se enseña de los lanzamientos.
type LaunchView struct {
	Armed     *Plan    `json:"armed" strict:"required"`
	Automatic *Plan    `json:"automatic" strict:"required"`
	Latest    *Attempt `json:"latest" strict:"required"`
	Change    *Change  `json:"change" strict:"required"`
}

// Resident es la observación del residente del Lanzador.
type Resident struct {
	Online, Protected, Running bool
	Execution                  *ipc.ExecutionStatus
}

// LaunchProfile es lo que hace falta del perfil guardado.
type LaunchProfile struct {
	Name             string
	Empty            bool
	DecisionRequired bool
}

// Launcher es lo que el Calendario necesita del Lanzador. Los errores son
// *module.Error; Profile falla con launcherConflict si la revisión no es esa.
type Launcher interface {
	Resident() Resident
	Profile(id, revision string) (LaunchProfile, error)
	Launch(generation, profile, revision, instance string) (request string, err error)
}

func checkedLaunch(e *ipc.ExecutionStatus) bool {
	return e != nil && slices.Contains(e.Capabilities, ipc.CapabilityRevisionCheckedLaunch)
}

// clock separa la hora de pared del reloj monótono para notar los saltos.
type clock struct {
	wall int64
	mono time.Time
}

func clockOf(now time.Time) clock { return clock{now.UnixMilli(), now} }

type binding struct {
	plan                           Plan
	revision, generation, instance string
	// person es la huella de la cuenta que armó; generation cambia en cada
	// arranque del núcleo.
	person   string
	deadline time.Time // cero en modo alerts
	since    int64
}

func newBinding(plan Plan, revision, generation, instance string, now clock) (binding, error) {
	b := binding{plan: plan, revision: revision, generation: generation, instance: instance, since: now.wall}
	if plan.Mode.Kind == "once" {
		delay := *plan.Mode.StartAt - leadMs - b.since
		if delay < 0 || delay > maxFutureMs {
			return b, module.ErrRejected
		}
		b.deadline = now.mono.Add(time.Duration(delay) * time.Millisecond)
	}
	return b, nil
}

type candidate struct {
	series string
	at     int64
}

type firing struct {
	binding binding
	candidate
}

type queued struct {
	generation, instance, request string
	run                           *uint64
	cursor                        uint64
	sent                          time.Time
}

// scope es el estado del núcleo del que depende un plan.
type scope struct {
	status  module.CoreStatus
	closing bool
}

func (s scope) stop(generation string) string {
	switch {
	case s.closing:
		return "hubClosed"
	case s.status.Rights != module.Connected:
		return "coreDisconnected"
	case s.status.Account() != generation:
		return "accountChanged"
	case s.status.Live:
		return "live"
	case !allowed(s.status.Access):
		return "rightsLost"
	}
	return ""
}

type inputs struct {
	scope
	resident                 Resident
	alertsReady, autoEnabled bool
	candidates               []candidate
}

type launches struct {
	armed, automatic *binding
	// away: el núcleo se cayó; back, cuándo volvió sin decir aún de quién es.
	away       bool
	back       time.Time
	latest     *Attempt
	change     *Change
	pending    *queued
	seen       *clock
	residentAt time.Time
	resident   Resident
}

func (l *launches) view() LaunchView {
	out := LaunchView{Latest: nil, Change: l.change}
	if l.armed != nil {
		plan := l.armed.plan
		out.Armed = &plan
	}
	if l.automatic != nil {
		plan := l.automatic.plan
		out.Automatic = &plan
	}
	if l.latest != nil {
		latest := *l.latest
		out.Latest = &latest
	}
	return out
}

func (l *launches) active() bool { return l.armed != nil || l.automatic != nil || l.pending != nil }

func (l *launches) install(b binding, now clock) {
	first := !l.active()
	slot := &l.automatic
	if b.plan.Mode.Kind == "once" {
		slot = &l.armed
	}
	old := *slot
	*slot = &b
	l.change = nil
	if old != nil {
		l.change = &Change{old.plan, "replaced"}
	}
	if first {
		l.seen = &now
	}
}

func (l *launches) stopSlot(slot **binding, reason string) {
	if old := *slot; old != nil {
		l.change = &Change{old.plan, reason}
		*slot = nil
	}
}

func (l *launches) stopAll(reason string) {
	l.stopSlot(&l.armed, reason)
	l.stopSlot(&l.automatic, reason)
}

func (l *launches) cancel(id string) {
	for _, slot := range []**binding{&l.armed, &l.automatic} {
		if *slot != nil && (*slot).plan.ArmID == id {
			l.stopSlot(slot, "user")
		}
	}
}

func jsonText(v string) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func (l *launches) unknown(reason string) {
	if l.pending != nil && l.latest != nil {
		l.latest.Progress = Progress{Kind: "unknown", Request: jsonText(l.pending.request), Reason: &reason}
	}
	l.pending = nil
}

// accountWait es lo que se espera la cuenta tras volver el núcleo.
const accountWait = 10 * time.Second

// awaitingCore: mientras el núcleo se relanza no se sabe quién es, así que ni se
// lanza ni se desarma.
func (l *launches) awaitingCore(status module.CoreStatus, now time.Time) bool {
	if status.Rights == module.Unavailable {
		l.away, l.back = true, time.Time{}
		return true
	}
	if l.away && status.Rights == module.Connected && status.AccountGeneration == nil {
		if l.back.IsZero() {
			l.back = now
		}
		if now.Sub(l.back) < accountWait {
			return true
		}
	}
	l.away = false
	return false
}

// rebind pasa lo armado a la generación nueva de la misma persona. Lo demás se
// vuelve a comprobar como siempre.
func (l *launches) rebind(status module.CoreStatus) {
	for _, b := range []*binding{l.armed, l.automatic} {
		if b != nil && b.person != "" && b.person == status.Person && status.AccountGeneration != nil {
			b.generation = status.Account()
		}
	}
}

// step revalida lo armado y devuelve lo que toca lanzar ahora.
func (l *launches) step(in inputs, now clock) *firing {
	// Con un cierre pendiente no se lanza ni se desarma: puede cancelarse.
	if in.closing || l.awaitingCore(in.status, now.mono) {
		return nil
	}
	l.rebind(in.status)
	stop := func(slot **binding) {
		b := *slot
		if b == nil {
			return
		}
		reason := in.stop(b.generation)
		r := &in.resident
		if reason == "" && (!r.Online || r.Protected || !checkedLaunch(r.Execution) || string(r.Execution.Instance) != b.instance) {
			reason = "residentUnavailable"
		}
		if reason != "" {
			l.stopSlot(slot, reason)
		}
	}
	stop(&l.armed)
	stop(&l.automatic)
	if p := l.pending; p != nil && (in.status.Rights != module.Connected || in.status.Account() != p.generation || !allowed(in.status.Access)) {
		l.unknown("scopeLost")
	}
	l.receipts(&in.resident, now.mono)
	if !in.alertsReady {
		l.stopSlot(&l.automatic, "alertsUnavailable")
	}
	if !in.autoEnabled {
		l.stopSlot(&l.automatic, "disabled")
	}
	previous := l.seen
	l.seen = &now
	if previous != nil {
		skew := now.wall - previous.wall - now.mono.Sub(previous.mono).Milliseconds()
		if max(skew, -skew) > clockSkewMs {
			l.stopAll("clockChanged")
			return nil
		}
	}
	return l.takeDue(in.candidates, now)
}

func (l *launches) takeDue(candidates []candidate, now clock) *firing {
	wall := now.wall
	var automatic, manual *firing
	if b := l.automatic; b != nil {
		since := b.since
		b.since = max(since, wall)
		var ready []candidate
		for _, c := range candidates {
			if c.at > wall && c.at-leadMs > since && c.at-leadMs <= wall {
				ready = append(ready, c)
			}
		}
		if len(ready) > 0 {
			best := slices.MinFunc(ready, func(a, b candidate) int { return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.series, b.series)) })
			automatic = &firing{*b, best}
		}
	}
	if b := l.armed; b != nil && b.plan.Mode.Kind == "once" && wall >= *b.plan.Mode.StartAt-leadMs && !now.mono.Before(b.deadline) {
		manual = &firing{*b, candidate{*b.plan.Mode.SeriesID, *b.plan.Mode.StartAt}}
	}
	if manual != nil || automatic != nil {
		l.change = nil
	}
	result := automatic
	if manual != nil {
		l.armed = nil
		expired := manual.at <= wall
		if expired {
			l.change = &Change{manual.binding.plan, "expired"}
		}
		if automatic != nil {
			l.change = &Change{automatic.binding.plan, "punctualPriority"}
		}
		if expired {
			return nil
		}
		result = manual
	}
	if l.pending != nil {
		if result != nil {
			l.change = &Change{result.binding.plan, "busy"}
		}
		return nil
	}
	return result
}

func kindOf(err error) string {
	var e *module.Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

// sent anota el resultado de pedir el lanzamiento.
func (l *launches) sent(f firing, request string, err error, resident *Resident, now time.Time) {
	var progress Progress
	switch {
	case err == nil:
		var cursor uint64
		if e := resident.Execution; e != nil {
			if n := len(e.Events); n > 0 {
				cursor = uint64(e.Events[n-1].Seq)
			} else if first := uint64(e.FirstRetainedSeq); first > 0 {
				cursor = first - 1
			}
		}
		l.pending = &queued{generation: f.binding.generation, instance: f.binding.instance, request: request, cursor: cursor, sent: now}
		progress = Progress{Kind: "queued", Request: jsonText(request)}
	case kindOf(err) == "io":
		reason := "unconfirmedWrite"
		progress = Progress{Kind: "unknown", Request: json.RawMessage("null"), Reason: &reason}
	default:
		reason := "io"
		switch kindOf(err) {
		case "launcherConflict":
			reason = "revisionChanged"
		case "busy":
			reason = "busy"
		case "calendarScheduleUnavailable":
			reason = "scheduleUnavailable"
		case "denied":
			reason = "rightsLost"
		case "coreUnavailable", "unsupported":
			reason = "residentUnavailable"
		}
		if reason != "busy" {
			l.stopSlot(&l.automatic, reason)
		}
		progress = Progress{Kind: "notSent", Reason: &reason}
	}
	l.latest = &Attempt{f.binding.plan.ArmID, f.binding.plan.ProfileName, f.series, f.at, progress}
}

func run(id uint64) *string { s := strconv.FormatUint(id, 10); return &s }

// receipts correlaciona el anillo de eventos del residente con lo encolado.
func (l *launches) receipts(resident *Resident, now time.Time) {
	p := l.pending
	if p == nil {
		return
	}
	e := resident.Execution
	switch {
	case !resident.Online || !checkedLaunch(e):
		l.unknown("residentUnavailable")
		return
	case string(e.Instance) != p.instance:
		l.unknown("residentRestarted")
		return
	case uint64(e.FirstRetainedSeq) > p.cursor+1:
		l.unknown("ringGap")
		return
	}
	for i := range e.Events {
		seq := uint64(e.Events[i].Seq)
		if seq <= p.cursor {
			continue
		}
		if seq != p.cursor+1 {
			l.unknown("ringGap")
			return
		}
		p.cursor = seq
		var progress *Progress
		terminal := false
		switch k := &e.Events[i].Kind; {
		case k.Kind == ipc.EventKindReceived && string(k.Request) == p.request:
			if k.ReceivedReceipt.Kind == ipc.LaunchReceiptAccepted {
				id := uint64(k.ReceivedReceipt.Run)
				p.run = &id
				progress = &Progress{Kind: "running", Request: jsonText(p.request), Run: run(id)}
			} else {
				terminal = true
				reason := string(k.ReceivedReceipt.Reason)
				progress = &Progress{Kind: "rejected", Request: jsonText(p.request), Reason: &reason}
			}
		case k.Kind == ipc.EventKindFinished && p.run != nil && uint64(k.Run) == *p.run:
			terminal = true
			outcome := k.FinishedOutcome
			progress = &Progress{Kind: "finished", Request: jsonText(p.request), Run: run(*p.run), Outcome: &outcome}
		}
		if progress != nil && l.latest != nil {
			l.latest.Progress = *progress
		}
		if terminal {
			l.pending = nil
			return
		}
	}
	if p.run == nil && now.Sub(p.sent) >= receiptWait {
		l.unknown("noReceipt")
	}
}

// launchTarget exige que la salida exista en la semana vigente.
func (s *store) launchTarget(id string, at, now int64, arming bool) error {
	if !text(id) || !nonblank(id) || at < 0 || at > TimestampLimit*1000 ||
		arming && (at-now < leadMs || at-now > maxFutureMs+leadMs) {
		return module.ErrRejected
	}
	s.cacheCurrent(now)
	if s.cached == nil {
		return errNoSchedule
	}
	i := slices.IndexFunc(s.cached.Series, func(x Series) bool { return x.ID == id })
	if i < 0 {
		return errNoSchedule
	}
	if values, err := starts(s.cached, &s.cached.Series[i], at, at+1); err != nil || !slices.Contains(values, at) {
		return module.ErrRejected
	}
	return nil
}

func (s *store) prepareLaunch(mode *LaunchMode, now int64) (*ConfigView, error) {
	s.load()
	s.loadConfig()
	if mode.Kind == "once" {
		return nil, s.launchTarget(*mode.SeriesID, *mode.StartAt, now, true)
	}
	s.cacheCurrent(now)
	if s.cached == nil {
		return nil, errNoSchedule
	}
	view, err := s.armAutoLaunch(*mode.ExpectedRevision)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

// launchSources son las salidas que los avisos dejarían lanzar.
func (s *store) launchSources(now int64) (ready, enabled bool, out []candidate) {
	s.cacheCurrent(now)
	ready, enabled = s.config.Documents.Alerts == "ready", s.config.Alerts.AutoLaunch
	if s.cached == nil {
		return ready, enabled, nil
	}
	for i := range s.cached.Series {
		x := &s.cached.Series[i]
		values, err := starts(s.cached, x, now, now+leadMs+1)
		if err != nil || len(values) == 0 || causeOf(s.cached, x, values[0], &s.config.Alerts, localZone) == noCause {
			continue
		}
		out = append(out, candidate{x.ID, values[0]})
	}
	return ready, enabled, out
}
