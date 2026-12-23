package calendar

import (
	"encoding/json"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

func TestNotices(t *testing.T) {
	s, base := setup(t)
	put(t, base, alertsFile, `{"leadMin":10,"bands":[{"seriesId":"daily","from":0,"to":1440}],"channels":{"windows":true,"inTrack":true,"sound":true}}`)
	s.loadConfig()
	s.cacheCurrent(monday)
	var n scheduler
	clock := time.Now()
	tick := func(wall int64, after time.Duration, enabled, track bool) []Notice {
		return n.tick(s.cached, &s.config.Alerts, wall, clock.Add(after), enabled, track, zoneOf(time.UTC))
	}
	before := monday + 49*minute // el aviso de la 01:00 toca a las 00:50
	if got := tick(before, 0, true, false); len(got) != 0 {
		t.Fatal("la primera vuelta solo marca desde cuándo", got)
	}
	got := tick(before+minute, 2*time.Second, true, false)
	if len(got) != 1 || got[0].Kind != "start" || *got[0].At != monday+3600_000 || got[0].Silent || got[0].ExpiresAt != before+2*minute {
		t.Fatalf("%+v", got)
	}
	if got := tick(before+minute, 4*time.Second, true, false); len(got) != 0 {
		t.Fatal("repetido")
	}
	for name, c := range map[string]struct {
		enabled, track bool
	}{"sin derecho": {false, false}, "en pista la franja calla": {true, true}} {
		n = scheduler{}
		tick(before, 0, c.enabled, c.track)
		if got := tick(before+minute, 2*time.Second, c.enabled, c.track); len(got) != 0 {
			t.Error(name, got)
		}
	}
	// Apagar y encender los avisos no entrega atrasados.
	n = scheduler{}
	tick(before, 0, true, false)
	n.observeWindows(before, false)
	n.observeWindows(before+minute, true)
	if got := tick(before+minute, 2*time.Second, true, false); len(got) != 0 {
		t.Fatal(got)
	}
	if _, err := n.test(1, -1, clock, false); kind(err) != "rejected" {
		t.Fatal(err)
	}
	first, err := n.test(1, monday, clock, true)
	if err != nil || first.Kind != "test" || !first.Silent {
		t.Fatal(err)
	}
	if _, err := n.test(2, monday, clock.Add(4*time.Second), false); kind(err) != "busy" {
		t.Fatal(err)
	}
	second, err := n.test(1, monday, clock.Add(5*time.Second), false)
	if err != nil || second.ID == first.ID {
		t.Fatal(err)
	}
}

const generation = "0000000000000000000000000000000000000000000000000000000000000001"

type fakeLauncher struct {
	resident Resident
	profile  LaunchProfile
	sent     []string
	err      error
	// generations es con qué generación se pidió cada lanzamiento.
	generations []string
}

func (f *fakeLauncher) Resident() Resident                            { return f.resident }
func (f *fakeLauncher) Profile(string, string) (LaunchProfile, error) { return f.profile, nil }
func (f *fakeLauncher) Launch(generation, profile, _, _ string) (string, error) {
	f.sent, f.generations = append(f.sent, profile), append(f.generations, generation)
	return "request-1", f.err
}

type host struct {
	module.Host
	status       module.CoreStatus
	now          time.Time
	policy       ipc.Policy
	events       []string
	background   []func(module.Host, any, error) error
	asked        []*module.Remote
	closing      bool
	unhandshaken bool
	account      string // generación observada tras relanzar; "" es la de siempre
}

func (h *host) Closing() bool    { return h.closing }
func (h *host) Handshaken() bool { return !h.unhandshaken }

func (h *host) Status() module.CoreStatus { return h.status }
func (h *host) Now() time.Time            { return h.now }
func (h *host) Subscribed(string) bool    { return true }
func (h *host) AccountObservation() any {
	p := h.policy
	p.CheckedAtMs = uint64(h.now.UnixMilli())
	observed := ipc.AccountObservation{Generation: generation, Policy: p}
	if h.account != "" {
		observed.Generation = ipc.AccountGeneration(h.account)
	}
	return observed
}
func (h *host) Emit(topic string, _ any) error { h.events = append(h.events, topic); return nil }
func (h *host) Ask(_ uint32, _ string, r *module.Remote) error {
	h.asked = append(h.asked, r)
	return nil
}
func (h *host) Background(_ any, done func(module.Host, any, error) error) error {
	h.background = append(h.background, done)
	return nil
}

func world(t *testing.T) (*Module, *host, *fakeLauncher) {
	t.Helper()
	_, base := setup(t)
	account := generation
	h := &host{now: time.UnixMilli(monday + 8*3600_000), status: module.CoreStatus{AccountGeneration: &account,
		Rights: module.Connected, Services: module.Connected, Access: module.AccessView{Verified: true, Calendar: true}},
		policy: ipc.Policy{Version: ipc.ControlVersion, Epoch: 1, Revision: 1, State: ipc.AccessState{Kind: ipc.AccessStateActive}, Calendar: true}}
	f := &fakeLauncher{profile: LaunchProfile{Name: "QA"}, resident: Resident{Online: true, Execution: &ipc.ExecutionStatus{
		Instance: "resident-1", Capabilities: []ipc.Capability{ipc.CapabilityRevisionCheckedLaunch}, FirstRetainedSeq: 1}}}
	return New(Options{Base: base, Launcher: f}), h, f
}

const revisionA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func armOnce(m *Module, h *host, at int64) (any, error) {
	raw, _ := json.Marshal(map[string]any{"method": "calendar.launchArm", "profile": "p", "baseRevision": revisionA,
		"armedGeneration": generation, "mode": map[string]any{"kind": "once", "seriesId": "weekly", "startAt": at}})
	return m.Request(h, 1, "calendar.launchArm", raw)
}

func TestArmRefusals(t *testing.T) {
	noon := monday + 12*3600_000
	for name, c := range map[string]struct {
		change func(*host, *fakeLauncher)
		at     int64
		want   string
	}{
		"sin calendario":     {func(h *host, _ *fakeLauncher) { h.status.Access.Calendar = false }, noon, "denied"},
		"en pista":           {func(h *host, _ *fakeLauncher) { h.status.Live = true }, noon, "denied"},
		"otra cuenta":        {func(h *host, _ *fakeLauncher) { h.status.AccountGeneration = nil }, noon, "denied"},
		"sin derechos":       {func(h *host, _ *fakeLauncher) { h.status.Rights = module.Unavailable }, noon, "denied"},
		"política en pista":  {func(h *host, _ *fakeLauncher) { h.policy.Live = true }, noon, "denied"},
		"política caducada":  {func(h *host, _ *fakeLauncher) { h.policy.State.Kind = ipc.AccessStateExpired }, noon, "denied"},
		"residente apagado":  {func(_ *host, f *fakeLauncher) { f.resident.Online = false }, noon, "coreUnavailable"},
		"residente antiguo":  {func(_ *host, f *fakeLauncher) { f.resident.Execution.Capabilities = nil }, noon, "unsupported"},
		"lanzando":           {func(_ *host, f *fakeLauncher) { f.resident.Running = true }, noon, "busy"},
		"perfil vacío":       {func(_ *host, f *fakeLauncher) { f.profile.Empty = true }, noon, "denied"},
		"salida inexistente": {func(*host, *fakeLauncher) {}, noon + 60_000, "rejected"},
		"demasiado cerca":    {func(h *host, _ *fakeLauncher) { h.now = time.UnixMilli(noon - leadMs + 1000) }, noon, "rejected"},
		"demasiado lejos":    {func(*host, *fakeLauncher) {}, noon + 14*day, "rejected"},
	} {
		m, h, f := world(t)
		c.change(h, f)
		if _, err := armOnce(m, h, c.at); kind(err) != c.want {
			t.Error(name, err)
		}
		if m.launch.active() {
			t.Error(name, "quedó armado")
		}
	}
}

func TestLaunchFiresOnceAndFollowsReceipts(t *testing.T) {
	m, h, f := world(t)
	noon := monday + 12*3600_000
	h.now = time.UnixMilli(noon - leadMs - 60_000)
	payload, err := armOnce(m, h, noon)
	if err != nil || payload.(armReply).Value.Armed == nil {
		t.Fatal(err)
	}
	must := func() {
		t.Helper()
		if err := m.Tick(h); err != nil {
			t.Fatal(err)
		}
	}
	must()
	if len(f.sent) != 0 {
		t.Fatal("antes de tiempo")
	}
	for h.now.Before(time.UnixMilli(noon - leadMs)) {
		h.now = h.now.Add(time.Second)
		must()
	}
	view := m.launch.view()
	if len(f.sent) != 1 || view.Armed != nil || view.Latest == nil || view.Latest.Progress.Kind != "queued" {
		t.Fatalf("%v %+v %+v", f.sent, view, view.Change)
	}
	f.resident.Execution.Events = []ipc.ExecutionEvent{{Seq: 1, Kind: ipc.EventKind{Kind: ipc.EventKindReceived, Request: "request-1",
		ReceivedReceipt: ipc.LaunchReceipt{Kind: ipc.LaunchReceiptAccepted, Run: 7}}}}
	h.now = h.now.Add(time.Second)
	m.launch.residentAt = time.Time{}
	must()
	if p := m.launch.latest.Progress; p.Kind != "running" || *p.Run != "7" {
		t.Fatal(p)
	}
	f.resident.Execution.Events = append(f.resident.Execution.Events, ipc.ExecutionEvent{Seq: 2,
		Kind: ipc.EventKind{Kind: ipc.EventKindFinished, Run: 7, FinishedOutcome: ipc.ChainOutcome{Kind: ipc.ChainOutcomeCompleted}}})
	h.now = h.now.Add(time.Second)
	m.launch.residentAt = time.Time{}
	must()
	if m.launch.latest.Progress.Kind != "finished" || m.launch.pending != nil || len(f.sent) != 1 {
		t.Fatal(m.launch.latest.Progress)
	}
}

func TestLaunchStopsAndUnknowns(t *testing.T) {
	now := time.UnixMilli(monday)
	execution := func() *ipc.ExecutionStatus {
		return &ipc.ExecutionStatus{Instance: "r", Capabilities: []ipc.Capability{ipc.CapabilityRevisionCheckedLaunch}, FirstRetainedSeq: 1}
	}
	account := "g"
	base := func() inputs {
		return inputs{scope: scope{status: module.CoreStatus{AccountGeneration: &account, Rights: module.Connected,
			Access: module.AccessView{Verified: true, Calendar: true}}},
			resident: Resident{Online: true, Execution: execution()}, alertsReady: true, autoEnabled: true}
	}
	auto := binding{plan: Plan{ArmID: "a", Mode: LaunchMode{Kind: "alerts"}}, generation: "g", instance: "r", since: monday}
	for reason, change := range map[string]func(*inputs){
		"coreDisconnected":    func(i *inputs) { i.status.Rights = module.Incompatible },
		"accountChanged":      func(i *inputs) { i.status.AccountGeneration = nil },
		"live":                func(i *inputs) { i.status.Live = true },
		"rightsLost":          func(i *inputs) { i.status.Access.Blocked = true },
		"residentUnavailable": func(i *inputs) { i.resident.Execution.Instance = "other" },
		"alertsUnavailable":   func(i *inputs) { i.alertsReady = false },
		"disabled":            func(i *inputs) { i.autoEnabled = false },
	} {
		var l launches
		l.install(auto, clockOf(now))
		in := base()
		change(&in)
		if l.step(in, clockOf(now.Add(time.Second))) != nil || l.automatic != nil || l.change == nil || l.change.Reason != reason {
			t.Error(reason, l.change)
		}
	}
	// Un cierre pendiente, que puede cancelarse, ni desarma ni lanza.
	var held launches
	held.install(auto, clockOf(now))
	closing := base()
	closing.closing = true
	if held.step(closing, clockOf(now.Add(time.Second))) != nil || held.automatic == nil || held.change != nil {
		t.Error("el cierre pendiente desarmó", held.change)
	}
	// Un salto del reloj de pared desarma.
	var l launches
	l.install(auto, clockOf(now))
	jumped := clock{monday + 3600_000, now.Add(time.Second)}
	if l.step(base(), jumped); l.change == nil || l.change.Reason != "clockChanged" {
		t.Error("salto", l.change)
	}
	for reason, change := range map[string]func(*ipc.ExecutionStatus){
		"residentRestarted": func(e *ipc.ExecutionStatus) { e.Instance = "new" },
		"ringGap":           func(e *ipc.ExecutionStatus) { e.FirstRetainedSeq = 9 },
		"noReceipt":         func(*ipc.ExecutionStatus) {},
	} {
		l := launches{latest: &Attempt{}, pending: &queued{instance: "r", request: "q", sent: now}}
		e := execution()
		change(e)
		l.receipts(&Resident{Online: true, Execution: e}, now.Add(receiptWait))
		if l.pending != nil || *l.latest.Progress.Reason != reason {
			t.Error(reason, l.latest.Progress)
		}
	}
	for err, want := range map[error][2]string{
		module.ErrBusy: {"notSent", "busy"}, module.ErrDenied: {"notSent", "rightsLost"},
		&module.Error{Kind: "launcherConflict"}: {"notSent", "revisionChanged"}, module.ErrIO: {"unknown", "unconfirmedWrite"},
		module.ErrUnsupported: {"notSent", "residentUnavailable"},
	} {
		var l launches
		l.sent(firing{binding: auto}, "", err, &Resident{}, now)
		if p := l.latest.Progress; p.Kind != want[0] || *p.Reason != want[1] {
			t.Error(err, p)
		}
	}
	// La puntual tiene prioridad sobre la automática.
	l = launches{}
	series, at := "once", monday+leadMs
	once := binding{plan: Plan{ArmID: "o", Mode: LaunchMode{Kind: "once", SeriesID: &series, StartAt: &at}}, deadline: now}
	old := auto
	old.since = monday - 1
	l.armed, l.automatic = &once, &old
	f := l.takeDue([]candidate{{"daily", monday + leadMs}}, clockOf(now))
	if f == nil || f.series != "once" || l.change.Reason != "punctualPriority" || l.armed != nil {
		t.Fatal(f, l.change)
	}
}

func TestPollingRefreshAndNoticeTest(t *testing.T) {
	m, h, _ := world(t)
	if err := m.Tick(h); err != nil || len(h.background) != 1 {
		t.Fatal(err, len(h.background))
	}
	call := func(method string) (any, error) {
		return m.Request(h, 2, method, []byte(`{"method":"`+method+`"}`))
	}
	if _, err := call("calendar.refresh"); err != module.ErrBusy {
		t.Fatal(err)
	}
	h.events = nil
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(h.background[0](h, ipc.ServicesReply{Result: ipc.ServicesReplyCalendar}, nil))
	h.now = h.now.Add(2 * time.Second)
	must(m.Tick(h))
	if len(h.events) != 1 || h.events[0] != "calendarRefreshed" || len(h.background) != 1 {
		t.Fatal(h.events)
	}
	if _, err := call("calendar.refresh"); err != module.ErrLater {
		t.Fatal(err)
	}
	if _, err := h.asked[0].Done(h, ipc.ServicesReply{Result: ipc.ServicesReplyError}, nil); kind(err) != "rejected" {
		t.Fatal(err)
	}
	h.events = nil
	if v, err := call("calendar.noticeTest"); err != nil || !v.(acceptedReply).Accepted || len(h.events) != 1 {
		t.Fatal(v, err)
	}
	m.options.NotificationsEnabled = func() bool { return false }
	if v, err := call("calendar.noticeTest"); err != nil || v.(acceptedReply).Accepted {
		t.Fatal(v, err)
	}
	h.status.Access.Calendar = false
	for _, method := range []string{"calendar.load", "calendar.configLoad", "calendar.historyLoad", "calendar.refresh"} {
		if _, err := call(method); err != module.ErrDenied {
			t.Error(method, err)
		}
	}
}
