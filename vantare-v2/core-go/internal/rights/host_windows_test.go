package rights

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

const clientEnv = "VANTARE_RIGHTS_TEST_CLIENT"

type clientJob struct {
	Pipe    string
	Account bool
	Request json.RawMessage
}

type clientResult struct {
	Response ipc.ControlResponse
	Account  ipc.AccountControlResponse
	Closed   bool // the server hung up without answering
	Current  bool // the policy was fresh when it arrived
}

// exchange is one request on its own connection, as every consumer does it.
func exchange(job clientJob) (clientResult, error) {
	var result clientResult
	stop, err := pipe.NewEvent()
	if err != nil {
		return result, err
	}
	defer stop.Close()
	// No clock decides here: an install waits for the disk, however slow, so the
	// client waits for an answer or a hang-up (go test -timeout is the backstop).
	var conn *pipe.Pipe
	for ; ; time.Sleep(10 * time.Millisecond) {
		if conn, err = pipe.Connect(job.Pipe, stop, pipe.IOTimeout); err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return result, err
		}
	}
	conn.SetTimeout(math.MaxInt64)
	defer conn.Close()
	if err := ipc.ControlWrite(conn, job.Request); err != nil {
		result.Closed = true
		return result, nil
	}
	if job.Account {
		result.Account, err = ipc.ControlRead[ipc.AccountControlResponse](conn)
	} else {
		result.Response, err = ipc.ControlRead[ipc.ControlResponse](conn)
	}
	result.Closed = err != nil
	result.Current = err == nil && result.Response.Policy.Current()
	return result, nil
}

// TestMain turns a copy of this binary into a real client process.
func TestMain(m *testing.M) {
	text, client := os.LookupEnv(clientEnv)
	if !client {
		os.Exit(m.Run())
	}
	var job clientJob
	if json.Unmarshal([]byte(text), &job) != nil {
		os.Exit(2)
	}
	result, err := exchange(job)
	if err != nil {
		os.Stderr.WriteString(err.Error())
		os.Exit(3)
	}
	if json.NewEncoder(os.Stdout).Encode(result) != nil {
		os.Exit(4)
	}
	os.Exit(0)
}

func request(t *testing.T, version uint32, sequence uint64, nonce, command, credential string) json.RawMessage {
	t.Helper()
	body := map[string]any{"command": command}
	if credential != "" {
		body["credential"] = credential
	}
	data, err := json.Marshal(map[string]any{"version": version, "sequence": sequence, "nonce": nonce, "command": body})
	must(t, err)
	return data
}

func photoName(t *testing.T) string {
	t.Helper()
	return "vantare-rights-test-" + strconv.Itoa(os.Getpid()) + "-" + rand.Text()
}

func startHost(t *testing.T, photo string, options Options, accept func(pipe.Peer, bool) bool) *Host {
	t.Helper()
	h, err := Start(photo, options, accept)
	must(t, err)
	t.Cleanup(func() { must(t, h.Close()) })
	return h
}

func anyPeer(pipe.Peer, bool) bool { return true }

// send runs one request from this process.
func send(t *testing.T, photo string, message json.RawMessage) clientResult {
	t.Helper()
	result, err := exchange(clientJob{Pipe: ipc.PipeName(photo), Request: message})
	must(t, err)
	return result
}

// The server is this process; every client is another one, admitted or not by
// the image Windows reports for it.
func TestAuthorizationBetweenProcessesByImage(t *testing.T) {
	image, err := os.Executable()
	must(t, err)
	binary, err := os.ReadFile(image)
	must(t, err)
	bin, outside := t.TempDir(), t.TempDir()
	clone := func(dir, name string) string {
		path := filepath.Join(dir, name)
		must(t, os.WriteFile(path, binary, 0700))
		return path
	}
	helper := clone(bin, "vantare-services.exe")
	overlays := clone(bin, "vantare-overlays.exe")
	engineer := clone(bin, "vantare-engineer.exe")
	intruder := clone(bin, "intruso.exe")
	impostor := clone(outside, "vantare-services.exe")

	const nonce = "test-nonce"
	photoSnapshot := photo(false)
	photo, root := photoName(t), t.TempDir()
	s := newSigner(t, "test")
	now := WallNow().Unix()
	credential := s.credential(t, now-10, ownerGrant(now+600))
	host := startHost(t, photo, Options{Root: root, Keys: s.public, Devices: Devices{device}, Epoch: 47, Nonce: nonce},
		consumers(bin, engineer))

	run := func(client string, account bool, message json.RawMessage) clientResult {
		t.Helper()
		job, err := json.Marshal(clientJob{ipc.PipeName(photo), account, message})
		must(t, err)
		cmd := exec.Command(client)
		cmd.Env = append(os.Environ(), clientEnv+"="+string(job))
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s: %v %s", filepath.Base(client), err, stderr.String())
		}
		var result clientResult
		must(t, json.Unmarshal(stdout.Bytes(), &result))
		return result
	}
	command := func(version uint32, sequence uint64, secret, name, text string) json.RawMessage {
		return request(t, version, sequence, secret, name, text)
	}
	read := command(ipc.ControlVersion, 1, "", ipc.ControlCommandRead, "")
	invalidate := command(ipc.ControlVersion, 1, nonce, ipc.ControlCommandInvalidate, "")
	account := command(ipc.ControlVersion, 1, "", ipc.ControlCommandReadAccountSession, "")
	active := func(when string) {
		t.Helper()
		got := run(overlays, false, read)
		p := got.Response.Policy
		if got.Closed || p.Epoch != 47 || !p.Engineer || !p.State.PermitsAccess() || !got.Current {
			t.Fatalf("%s: %+v", when, got)
		}
	}

	if got := run(overlays, true, account); got.Closed || got.Account.Observation != nil {
		t.Fatalf("account before install: %+v", got)
	}
	installed := run(helper, false, command(ipc.ControlVersion, 1, nonce, ipc.ControlCommandInstall, credential))
	if installed.Closed || installed.Response.Error != nil || !installed.Response.Policy.Engineer {
		t.Fatalf("install: %+v", installed)
	}
	active("after install")
	for _, reader := range []string{engineer, helper} {
		if got := run(reader, false, read); got.Closed || !got.Response.Policy.Engineer {
			t.Fatalf("%s cannot read: %+v", filepath.Base(reader), got)
		}
	}
	first := run(overlays, true, account)
	if first.Account.Observation == nil {
		t.Fatalf("reader without account observation: %+v", first)
	}
	renewed := run(helper, false, command(ipc.ControlVersion, 1, nonce, ipc.ControlCommandInstallOnline, credential))
	second := run(overlays, true, account)
	if renewed.Response.Error != nil || second.Account.Observation == nil ||
		second.Account.Observation.Generation != first.Account.Observation.Generation ||
		second.Account.Observation.Policy.Revision <= first.Account.Observation.Policy.Revision {
		t.Fatalf("renewal: %+v %+v", renewed, second)
	}

	for name, attempt := range map[string]struct {
		client  string
		message json.RawMessage
	}{
		"reader with the nonce":   {overlays, invalidate},
		"engineer with the nonce": {engineer, invalidate},
		"wrong nonce":             {helper, command(ipc.ControlVersion, 1, "false", ipc.ControlCommandInvalidate, "")},
		"empty nonce":             {helper, command(ipc.ControlVersion, 1, "", ipc.ControlCommandInvalidate, "")},
		"other sequence":          {helper, command(ipc.ControlVersion, 2, nonce, ipc.ControlCommandInvalidate, "")},
		"unknown image reads":     {intruder, read},
		"unknown image revokes":   {intruder, invalidate},
		"right name, other dir":   {impostor, invalidate},
		"impostor reads":          {impostor, read},
	} {
		if got := run(attempt.client, false, attempt.message); !got.Closed {
			t.Errorf("%s was answered: %+v", name, got)
		}
	}
	for _, version := range []uint32{ipc.ControlVersion - 1, ipc.ControlVersion + 1} {
		got := run(helper, false, command(version, 1, nonce, "FutureMutation", ""))
		p := got.Response.Policy
		if got.Closed || got.Response.Version != ipc.ControlVersion || p.State.Kind != ipc.AccessStateUpdateRequired ||
			p.State.PermitsAccess() || got.Response.Error == nil {
			t.Fatalf("version %d: %+v", version, got)
		}
	}
	active("after every rejected request")

	revoked := run(helper, false, invalidate)
	if revoked.Closed || revoked.Response.Error != nil || revoked.Response.Policy.Engineer ||
		revoked.Response.Policy.State.Kind != ipc.AccessStateRevoked {
		t.Fatalf("invalidate: %+v", revoked)
	}
	if got := run(overlays, true, account); got.Account.Observation != nil {
		t.Fatalf("account after logout: %+v", got)
	}
	if got := run(overlays, false, read); got.Response.Policy.State.Kind != ipc.AccessStateRevoked {
		t.Fatalf("read after logout: %+v", got)
	}
	must(t, host.Close())
	o := open(t, root, s.public, WallNow())
	if p := advance(t, o, photoSnapshot, WallNow().Unix(), 0); p.Catalog != ipc.CatalogAccessFree {
		t.Fatalf("tombstone after restart: %+v", p)
	}
}

func TestProductionConsumersCoverOnlyTheShippedImages(t *testing.T) {
	bin, outside := t.TempDir(), t.TempDir()
	marker := func(dir, name string) pipe.Peer {
		path := filepath.Join(dir, name)
		must(t, os.WriteFile(path, []byte("identity marker, never run"), 0600))
		return pipe.Peer{Image: path}
	}
	accept := consumers(bin, filepath.Join(bin, "vantare-engineer.exe"))
	for _, name := range []string{"vantare-overlays.exe", "vantare-overlays-rune.exe", "vantare-relativo.exe",
		"vantare-motor-overlays.exe", "vantare-hub.exe", "vantare.exe",
		"vantare-engineer.exe", "vantare-services.exe"} {
		peer := marker(bin, name)
		if !accept(peer, false) || accept(peer, true) != (name == "vantare-services.exe") {
			t.Errorf("%s: read %v mutate %v", name, accept(peer, false), accept(peer, true))
		}
	}
	for _, peer := range []pipe.Peer{marker(outside, "vantare-overlays-rune.exe"), marker(bin, "otro.exe"),
		marker(outside, "vantare-relativo.exe"), marker(bin, "vantare-relativo-qa.exe"), marker(bin, "vantare-relative.exe"),
		marker(outside, "vantare-motor-overlays.exe"), marker(bin, "vantare-motor.exe"), marker(bin, "vantare-motor-overlays-qa.exe"),
		{Image: filepath.Join(outside, "missing.exe")}, {}} {
		if accept(peer, false) || accept(peer, true) {
			t.Errorf("%q admitted", peer.Image)
		}
	}
}

func TestHostWithoutTrustRootsOrIdentityNeverGrants(t *testing.T) {
	s := newSigner(t, "test")
	now := WallNow().Unix()
	credential := s.credential(t, now-1, nil)
	install := request(t, ipc.ControlVersion, 1, "n", ipc.ControlCommandInstall, credential)
	read := request(t, ipc.ControlVersion, 1, "", ipc.ControlCommandRead, "")

	for name, options := range map[string]Options{
		"sin claves":       {Root: t.TempDir(), Devices: Devices{device}, Nonce: "n"},
		"claves inválidas": {Root: t.TempDir(), Keys: "bad", Devices: Devices{device}, Nonce: "n"},
	} {
		photo := photoName(t)
		startHost(t, photo, options, anyPeer)
		got := send(t, photo, install)
		if got.Response.Error == nil || *got.Response.Error != ipc.Unavailable {
			t.Fatalf("%s: %+v", name, got)
		}
		p := send(t, photo, read).Response.Policy
		if p.State.Kind != ipc.AccessStateUnconfigured || p.State.PermitsAccess() || p.Engineer || p.Revision == 0 {
			t.Fatalf("%s: %+v", name, p)
		}
		if _, err := os.Stat(namespace(options.Root)); name == "sin claves" && err == nil {
			t.Fatal("the store was opened without trust roots")
		}
	}

	for _, hasBinding := range []bool{false, true} {
		root := t.TempDir()
		o := open(t, root, s.public, WallNow())
		if hasBinding {
			must(t, o.Install(credential, WallNow(), 0))
		}
		must(t, o.Close())
		photo := photoName(t)
		host := startHost(t, photo, Options{Root: root, Keys: s.public, Nonce: "n"}, anyPeer)
		got := send(t, photo, install)
		if got.Response.Error == nil || *got.Response.Error != ipc.Unavailable ||
			send(t, photo, read).Response.Policy.State.PermitsAccess() {
			t.Fatalf("missing identity: %+v", got)
		}
		must(t, host.Close())
		o = open(t, root, s.public, WallNow())
		if (o.boundSubject != "") != hasBinding {
			t.Fatal("missing local identity is not evidence against the binding")
		}
		must(t, o.Install(credential, WallNow(), 0))
		must(t, o.Close())
	}

	// A host without a nonce admits no mutation at all.
	photo := photoName(t)
	startHost(t, photo, Options{Root: t.TempDir(), Keys: s.public, Devices: Devices{device}}, anyPeer)
	if got := send(t, photo, request(t, ipc.ControlVersion, 1, "", ipc.ControlCommandInstall, credential)); !got.Closed {
		t.Fatalf("mutation without nonce: %+v", got)
	}
}

func TestCachedClockRejectionIsDefinitiveOnTheWireButOnlineIsNot(t *testing.T) {
	s := newSigner(t, "test")
	now := WallNow()
	current, older := s.credential(t, now.Unix()+30, nil), s.credential(t, now.Unix()-10, nil)
	root := t.TempDir()
	o := open(t, root, s.public, now)
	must(t, o.Install(current, now, 0))
	latest := stored(t, o.store, "authority")["clock"].(map[string]any)["latest_issued"]
	binding := storedText(t, o.store, "binding")
	must(t, o.Close())
	photo := photoName(t)
	host := startHost(t, photo, Options{Root: root, Keys: s.public, Devices: Devices{device}, Nonce: "n"}, anyPeer)
	for command, want := range map[string]string{ipc.ControlCommandInstall: ipc.Rejected, ipc.ControlCommandInstallOnline: ipc.Unavailable} {
		got := send(t, photo, request(t, ipc.ControlVersion, 1, "n", command, older))
		if got.Response.Error == nil || *got.Response.Error != want {
			t.Fatalf("%s: %+v", command, got)
		}
	}
	bad := send(t, photo, request(t, ipc.ControlVersion, 1, "n", ipc.ControlCommandInstall, current+"x"))
	if bad.Response.Error == nil || *bad.Response.Error != ipc.InvalidCredential {
		t.Fatalf("corrupt credential: %+v", bad)
	}
	must(t, host.Close())
	store, err := license.OpenStore(root, "core-rights-v1")
	must(t, err)
	defer store.Close()
	if storedText(t, store, "binding") != binding ||
		latest == nil || stored(t, store, "authority")["clock"].(map[string]any)["latest_issued"] != latest {
		t.Fatal("a rejected install changed durable state")
	}
}

func TestHostServesAtMostEightClientsAndClosesPromptly(t *testing.T) {
	photo := photoName(t)
	host := startHost(t, photo, Options{Root: t.TempDir()}, anyPeer)
	stop, err := pipe.NewEvent()
	must(t, err)
	defer stop.Close()
	var idle []*pipe.Pipe
	defer func() {
		for _, conn := range idle {
			_ = conn.Close()
		}
	}()
	for len(idle) < 8 {
		conn, err := pipe.Connect(ipc.PipeName(photo), stop, time.Second)
		if err != nil {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		idle = append(idle, conn)
	}
	time.Sleep(100 * time.Millisecond)
	if got := send(t, photo, request(t, ipc.ControlVersion, 1, "", ipc.ControlCommandRead, "")); !got.Closed {
		t.Fatalf("ninth client served: %+v", got)
	}
	began := time.Now()
	must(t, host.Close())
	if elapsed := time.Since(began); elapsed > 2*time.Second {
		t.Fatalf("close waited for idle clients: %v", elapsed)
	}
}

// lockProbe fails the test if the reply is written with the state still locked.
type lockProbe struct {
	bytes.Buffer
	request *bytes.Reader
	host    *Host
	held    bool
}

func (l *lockProbe) Read(data []byte) (int, error) { return l.request.Read(data) }
func (l *lockProbe) Write(data []byte) (int, error) {
	if l.host.stateMu.TryLock() {
		l.host.stateMu.Unlock()
	} else {
		l.held = true
	}
	return l.Buffer.Write(data)
}

func TestReplyIsWrittenWithoutHoldingTheStateLock(t *testing.T) {
	for _, command := range []string{ipc.ControlCommandRead, ipc.ControlCommandReadAccountSession,
		ipc.ControlCommandInvalidate, ipc.ControlCommandInstall, ipc.ControlCommandInstallOnline} {
		credential := ""
		if command == ipc.ControlCommandInstall || command == ipc.ControlCommandInstallOnline {
			credential = "test-only-invalid"
		}
		var frame bytes.Buffer
		must(t, ipc.ControlWrite(&frame, request(t, ipc.ControlVersion, 1, "n", command, credential)))
		initial := domain.DefaultSnapshot()
		h := &Host{policy: ipc.Denied(ipc.AccessState{Kind: ipc.AccessStateUnavailable}), nonce: []byte("n"),
			latest: observed{view: viewOf(&initial)}, start: time.Now()}
		probe := &lockProbe{request: bytes.NewReader(frame.Bytes()), host: h}
		if _, err := h.dispatch(probe, true); err != nil || probe.held || probe.Len() == 0 {
			t.Fatalf("%s: held %v, %v", command, probe.held, err)
		}
	}
}

func TestEntryTimeSurvivesPauseOnlyForTheSameLiveSession(t *testing.T) {
	begin := wall(1_790_900_000)
	snapshot := *photo(true)
	initial := domain.DefaultSnapshot()
	previous := observed{view: viewOf(&initial)}
	observe := func(at int64) time.Time {
		seen := viewOf(&snapshot)
		previous = observed{seen, sessionEntryTime(previous, seen, begin.Add(ticks(at)))}
		return previous.entry
	}
	entered := begin.Add(ticks(5))
	if observe(5) != entered {
		t.Fatal("entry")
	}
	for _, step := range []struct {
		at    int64
		state domain.SourceState
	}{{10, domain.SourceStatePaused}, {1800, domain.SourceStatePaused}, {1801, domain.SourceStateLive},
		{2000, domain.SourceStateStale}, {4000, domain.SourceStatePaused}} {
		snapshot.State.SourceState = step.state
		if observe(step.at) != entered {
			t.Fatalf("new entry time at %d", step.at)
		}
	}
	snapshot.State.Session.ID++
	if !observe(0).IsZero() {
		t.Fatal("a different paused session kept the entry")
	}
	snapshot.State.Session.ID--
	previous = observed{viewOf(&snapshot), entered}
	snapshot.Origin.Source.Kind = domain.SourceKindReplay
	if !observe(0).IsZero() {
		t.Fatal("replay kept a paused live entry")
	}
	snapshot.Origin.Source.Kind, snapshot.State.SourceState = domain.SourceKindLive, domain.SourceStateWaiting
	if !observe(0).IsZero() {
		t.Fatal("waiting kept the entry")
	}
	snapshot.State.SourceState = domain.SourceStatePaused
	if !observe(0).IsZero() {
		t.Fatal("pause created an entry")
	}
	snapshot.State.SourceState = domain.SourceStateLive
	if observe(5000) != begin.Add(ticks(5000)) {
		t.Fatal("new entry")
	}
}

func TestUsageIsOncePerLiveSession(t *testing.T) {
	var usage usageSession
	seen := view{simulator: "lmu", source: domain.SourceKindLive, state: domain.SourceStateLive}
	step := func(want string) {
		t.Helper()
		if got := usage.observe(seen); got != want {
			t.Fatalf("%+v: %q", seen, got)
		}
	}
	step("lmu")
	step("")
	for _, state := range []domain.SourceState{domain.SourceStatePaused, domain.SourceStateStale} {
		seen.state = state
		step("")
		seen.state = domain.SourceStateLive
		step("")
	}
	seen.session++
	step("lmu")
	seen.state = domain.SourceStatePaused
	step("")
	seen.epoch++
	seen.state = domain.SourceStateLive
	step("lmu")
	seen.state = domain.SourceStateWaiting
	step("")
	seen.state = domain.SourceStateLive
	step("lmu")
	seen.source = domain.SourceKindReplay
	step("")
	seen.source, seen.simulator = domain.SourceKindLive, ""
	step("")
	// ACC cuenta como LMU; lo desconocido no.
	seen = view{simulator: "acc", source: domain.SourceKindLive, state: domain.SourceStateLive, session: 9}
	step("acc")
	step("")
	seen.simulator, seen.session = "unknown", 10
	step("")
}

func TestOnlyOwnerRejectionsAreDefinitiveOnTheWire(t *testing.T) {
	for _, cached := range []bool{false, true} {
		for err, want := range map[error]string{
			services.ErrStorage:                                ipc.Unavailable,
			services.ErrUnconfigured:                           ipc.Unavailable,
			services.ErrProtocol:                               ipc.Unavailable,
			services.ErrAuthentication:                         ipc.Unavailable,
			services.ErrAccountConflict:                        ipc.Unavailable,
			services.CoreError{Failure: services.CoreRejected}: ipc.Unavailable,
			services.ErrDenied:                                 ipc.Rejected,
			services.ErrExpired:                                ipc.Rejected,
			services.ErrDeviceLimit:                            ipc.Rejected,
			services.ErrConflict:                               ipc.Rejected,
			services.ErrInvalidCredential:                      ipc.InvalidCredential,
		} {
			if got := responseError(err, cached); got != want {
				t.Errorf("%v cached=%v: %s", err, cached, got)
			}
		}
	}
	if responseError(services.ErrClock, false) != ipc.Unavailable || responseError(services.ErrClock, true) != ipc.Rejected {
		t.Error("clock")
	}
}
