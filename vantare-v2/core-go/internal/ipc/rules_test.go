package ipc

// Reglas que se rompieron a propósito sin que ninguna prueba cayera.

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/jsonx"
)

// with devuelve el documento de value con un cambio en su árbol.
func with(t *testing.T, value any, change func(map[string]any)) []byte {
	t.Helper()
	data, err := jsonx.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var tree map[string]any
	if err := json.Unmarshal(data, &tree); err != nil {
		t.Fatal(err)
	}
	change(tree)
	data, _ = json.Marshal(tree)
	return data
}

func TestClosedDocumentsRejectWhatTheyDoNotKnow(t *testing.T) {
	policy := Denied(AccessState{Kind: AccessStateActive})
	for _, document := range []any{
		policy, SupervisorHello{}, AccountProfile{}, DefaultEngineerSettings(), EngineerMessage{},
		ControlRequest{Command: ControlCommand{Command: ControlCommandRead}}, CoreLink{}, Participation{}, ReportDraft{},
	} {
		fresh := func() any {
			switch document.(type) {
			case Policy:
				return new(Policy)
			case SupervisorHello:
				return new(SupervisorHello)
			case AccountProfile:
				return new(AccountProfile)
			case EngineerSettings:
				return new(EngineerSettings)
			case EngineerMessage:
				return new(EngineerMessage)
			case ControlRequest:
				return new(ControlRequest)
			case CoreLink:
				return new(CoreLink)
			case Participation:
				return new(Participation)
			}
			return new(ReportDraft)
		}()
		if err := json.Unmarshal(with(t, document, func(map[string]any) {}), fresh); err != nil {
			t.Errorf("%T: %v", document, err)
		}
		if json.Unmarshal(with(t, document, func(m map[string]any) { m["future"] = 1 }), fresh) == nil {
			t.Errorf("%T acepta un campo desconocido", document)
		}
	}
	var out Policy
	if json.Unmarshal(with(t, policy, func(m map[string]any) { delete(m, "catalog") }), &out) == nil {
		t.Error("Policy sin catalog")
	}
}

func TestFrameLimits(t *testing.T) {
	empty := []byte{0, 0, 0, 0}
	if _, err := ControlRead[json.RawMessage](bytes.NewReader(empty)); err != ErrInvalidData {
		t.Errorf("trama de control vacía: %v", err)
	}
	if _, err := ServicesRead[json.RawMessage](bytes.NewReader(empty)); err != ErrInvalidData {
		t.Errorf("trama de servicios vacía: %v", err)
	}
	text := func(n int) string { return strings.Repeat("x", n-2) }
	if ControlWrite(io.Discard, text(64<<10)) != nil || ControlWrite(io.Discard, text(64<<10+1)) == nil {
		t.Error("límite de control: 64 KiB")
	}
	if ServicesWrite(io.Discard, text(MaxFrame)) != nil || ServicesWrite(io.Discard, text(MaxFrame+1)) == nil {
		t.Error("límite de servicios: 128 KiB")
	}
}

func TestPolicyFreshnessRules(t *testing.T) {
	good := Policy{Version: ControlVersion, Epoch: 1, Revision: 1, CheckedAtMs: 100, State: AccessState{Kind: AccessStateActive}}
	if !good.FreshAt(100) || !good.PermitsLaunch(100) || !PermitsAnswer(good, LauncherActionStop, 100) {
		t.Fatal("política válida rechazada")
	}
	stale, live, anonymous := good, good, good
	stale.Revision, live.Live, anonymous.Epoch = 0, true, 0
	if stale.FreshAt(100) || live.PermitsLaunch(100) || anonymous.PermitsLaunch(100) || PermitsAnswer(anonymous, LauncherActionStop, 100) {
		t.Fatal("aceptó sin revisión, en pista o sin época")
	}
	for _, sequence := range []uint64{0, 2} {
		if _, err := (AccountControlResponse{Version: ControlVersion, Sequence: sequence}).Validate(100); err == nil {
			t.Errorf("secuencia %d", sequence)
		}
	}
	for locale, ok := range map[string]bool{"es": true, "en": true, "it": true, "pt-BR": true, "fr": false, "ES": false} {
		settings := DefaultEngineerSettings()
		settings.Locale = locale
		if (settings.Validate() == nil) != ok {
			t.Errorf("locale %s", locale)
		}
	}
}

func TestLauncherCheckedFields(t *testing.T) {
	hex := strings.Repeat("a", 64)
	for _, c := range []struct {
		decision string
		ok       bool
	}{{"1", true}, {"0", false}, {"01", false}, {"+1", false}, {"", false}} {
		var scope QuestionScope
		data := `{"decision":"` + c.decision + `","run":"1","revision":"` + hex + `","account":"` + hex + `"}`
		if (strictJSON([]byte(data), &scope) == nil) != c.ok {
			t.Errorf("decisión %q", c.decision)
		}
	}
	for n, ok := range map[int]bool{0: false, IDLimit: true, IDLimit + 1: false} {
		var owner ProfileOwnership
		data := `{"profile":"` + strings.Repeat("p", n) + `","owned_live":true}`
		if (strictJSON([]byte(data), &owner) == nil) != ok {
			t.Errorf("perfil de %d", n)
		}
	}
}

func TestExecutionStatusLimits(t *testing.T) {
	hex := strings.Repeat("a", 64)
	run := func(id RunID) EventKind { return EventKind{Kind: EventKindStarted, Run: id} }
	base := func() *ExecutionStatus {
		return &ExecutionStatus{Instance: ResidentInstance(hex), FirstRetainedSeq: 1,
			Capabilities: []Capability{CapabilityLiveProfileOwnership, CapabilityStepResultsRetry},
			Events:       []ExecutionEvent{{Seq: 1, Kind: run(1)}}}
	}
	kept := func(s *ExecutionStatus) bool {
		data, err := jsonx.Marshal(LauncherStatus{Extension: s})
		if err != nil {
			t.Fatal(err)
		}
		var out LauncherStatus
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out.Extension != nil
	}
	profiles := func(n int) *ExecutionStatus {
		s := base()
		s.Ownership = &Ownership{Kind: OwnershipKnown, Revision: hex}
		for i := range n {
			s.Ownership.Profiles = append(s.Ownership.Profiles, ProfileOwnership{Profile: strconv.Itoa(i)})
		}
		return s
	}
	steps := func(n int) *ExecutionStatus {
		s := base()
		s.Results = &RunResults{Run: 1, Profile: "p", Revision: hex, Account: AccountGeneration(hex), Mode: RunModeProfile}
		for i := range n {
			s.Results.Steps = append(s.Results.Steps, StepResult{Index: uint16(i), State: StepStateReady})
		}
		return s
	}
	if !kept(base()) || !kept(profiles(ProfileLimit)) || !kept(steps(StepLimit)) {
		t.Fatal("estado válido descartado")
	}
	if kept(profiles(ProfileLimit+1)) || kept(steps(StepLimit+1)) || kept(steps(0)) {
		t.Fatal("límites de perfiles o pasos")
	}
	// Ningún evento puede anunciar una ejecución que aún no existe.
	for _, kind := range []EventKind{
		run(2),
		{Kind: EventKindFinished, Run: 2, FinishedOutcome: ChainOutcome{Kind: ChainOutcomeCompleted}},
		{Kind: EventKindReceived, Request: RequestID(hex[:32]), ReceivedReceipt: LaunchReceipt{Kind: LaunchReceiptAccepted, Run: 2}},
		{Kind: EventKindOrderReceived, Request: RequestID(hex[:32]), OrderReceivedReceipt: OrderReceipt{Kind: OrderReceiptAccepted, Run: 2}},
	} {
		s := base()
		s.Events[0].Kind = kind
		if kept(s) {
			t.Errorf("%s con ejecución futura", kind.Kind)
		}
	}
}

func TestSnapshotLimits(t *testing.T) {
	photo := func(history int, secs uint64) error {
		s := goldenPhotos(t, "lmu", 100000)[0]
		data := with(t, SnapshotToDTO(&s, All()), func(m map[string]any) {
			player := m["state"].(map[string]any)["player"].(map[string]any)
			laps := make([]any, history)
			for i := range laps {
				laps[i] = []any{i, 1.5}
			}
			player["fuel_history"] = laps
			m["origin"].(map[string]any)["received_at"] = map[string]any{"secs": secs, "nanos": 0}
		})
		_, err := SnapshotFromJSON(data)
		return err
	}
	if err := photo(10, 1); err != nil {
		t.Fatal(err)
	}
	if photo(11, 1) == nil || photo(1, 1<<62) == nil {
		t.Fatal("once vueltas o una duración desbordada")
	}
}

// Las fotos van a 60 Hz con algunas décimas de baile: una demanda de 33 ms
// recibe una de cada dos siempre, sin saltarse ninguna por llegar «pronto».
func TestCadenceToleratesPhotoJitter(t *testing.T) {
	var d Demand
	d.Request(Relative, 33)
	d.Request(SessionClock, 250)
	var c cadence
	jitter := []time.Duration{0, 400, -400, 300, -300, 0, -400, 400}
	last, longest, clocks := time.Duration(0), time.Duration(0), 0
	for i := range 6000 {
		now := time.Duration(i)*time.Second/60 + (jitter[i%len(jitter)]+500)*time.Microsecond
		out := c.due(d, now, false)
		if out.Contains(SessionClock) {
			clocks++
		}
		if !out.Contains(Relative) {
			continue
		}
		if i > 0 && now-last < 32*time.Millisecond {
			t.Fatalf("foto %d: a %v de la anterior", i, now-last)
		}
		longest, last = max(longest, now-last), now
	}
	if longest > 35*time.Millisecond {
		t.Fatalf("hueco de %v", longest)
	}
	if clocks != 400 {
		t.Fatalf("reloj: %d entregas en 100 s", clocks)
	}
}
