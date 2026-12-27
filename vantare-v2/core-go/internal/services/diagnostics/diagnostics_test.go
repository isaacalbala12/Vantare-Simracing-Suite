package diagnostics

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

func choose(t *testing.T, root string, allowed bool) Privacy {
	t.Helper()
	p, err := Save(root, Privacy{Crashes: allowed, Usage: allowed, CrashesDecided: true, UsageDecided: true}, func(p Privacy) error {
		data, _ := jsonx.Marshal(p)
		return os.WriteFile(filepath.Join(root, PrivacyFile), data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var live = Usage{Event: LiveSessionStarted, Simulator: "lmu"}

func deliver(t *testing.T, root string, s *Server) error {
	return flush(context.Background(), root, HTTP(t), s.Base, "public-test")
}

func files(root, folder string) int {
	entries, _ := os.ReadDir(filepath.Join(root, folder))
	return len(entries)
}

func TestNothingIsQueuedWithoutExplicitConsent(t *testing.T) {
	root := t.TempDir()
	for _, document := range []string{"", `{"crashes":true,"usage":true}`, `{"crashes":false,"usage":false,"crashes_decided":true}`} {
		if document != "" {
			os.WriteFile(filepath.Join(root, PrivacyFile), []byte(document), 0o600)
		}
		os.MkdirAll(filepath.Join(root, "crashes"), 0o700)
		os.WriteFile(filepath.Join(root, "crashes/00.json"), []byte("{}"), 0o600)
		s := Start(t)
		if err := deliver(t, root, s); err != nil {
			t.Fatal(err)
		}
		if err := writeCrash(root); err != nil || enqueue(root, live) != nil || enqueueOnce(root, Usage{Event: UsageOptIn}) != nil {
			t.Fatal(err)
		}
		if len(s.Requests()) != 0 || files(root, "crashes") != 0 || files(root, "usage") != 0 {
			t.Fatal(document)
		}
	}
	p, err := Load(root)
	if err != nil || p.Usage || p.Crashes {
		t.Fatal(p, err)
	}
	if id, err := ConsentedUsageID(root); err != nil || id != nil {
		t.Fatal(id, err)
	}
}

func TestOnceAndRevocation(t *testing.T) {
	root := t.TempDir()
	choose(t, root, true)
	for range 2 {
		if err := enqueueOnce(root, Usage{Event: AccountSignedIn}); err != nil {
			t.Fatal(err)
		}
	}
	// La instalación se observa antes que la cuenta, una sola vez.
	first, _ := os.ReadFile(slot(root, "usage", 0))
	if files(root, "usage") != 2 || !strings.Contains(string(first), InstallationObserved) {
		t.Fatal(files(root, "usage"), string(first))
	}
	before, err := ConsentedUsageID(root)
	if err != nil || before == nil || !validUUID4(*before) {
		t.Fatal(err)
	}
	p := choose(t, root, false)
	if p.Generation != 1 || files(root, "usage") != 0 || exists(filepath.Join(root, "anonymous-id")) || exists(filepath.Join(root, "account-observed-v1")) {
		t.Fatal("revocación", p)
	}
	choose(t, root, true)
	after, _ := ConsentedUsageID(root)
	if after == nil || *after == *before {
		t.Fatal("identidad nueva tras revocar")
	}
	// Un evento autorizado en otra generación no se publica.
	if err := authorized(root, 0, usageAllowed, func() error { t.Fatal("generación vieja"); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestQueueIsBoundedAndAtomic(t *testing.T) {
	root := t.TempDir()
	choose(t, root, true)
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 8 {
				queue(root, "crashes", crash{Message: "native_panic"})
			}
		}()
	}
	group.Wait()
	if files(root, "crashes") != queueLimit {
		t.Fatal(files(root, "crashes"))
	}
	IsErr(t, queue(root, "crashes", crash{}), services.ErrTooLarge)
}

func TestSendRemovesOnlyConfirmed(t *testing.T) {
	root := t.TempDir()
	choose(t, root, true)
	if err := writeCrash(root); err != nil {
		t.Fatal(err)
	}
	s := Start(t, Reply{503, "{}"}, Reply{200, `{"status":0}`}, Reply{200, `{"status":"Ok"}`})
	IsErr(t, deliver(t, root, s), services.ErrOffline)
	IsErr(t, deliver(t, root, s), services.ErrProtocol)
	if err := deliver(t, root, s); err != nil || files(root, "crashes") != 0 {
		t.Fatal(err)
	}
	for _, r := range s.Requests() {
		var body struct {
			Event      string
			Properties map[string]any
		}
		if json.Unmarshal([]byte(r.Body), &body) != nil || body.Event != "crash" || body.Properties["code"] != "native_panic" ||
			body.Properties["$geoip_disable"] != true || body.Properties["$process_person_profile"] != false ||
			body.Properties["message"] != nil || body.Properties["backtrace"] != nil {
			t.Fatal(r.Body)
		}
		if _, ok := body.Properties["$ip"]; !ok {
			t.Fatal("sin $ip nulo")
		}
	}
}

func TestPartialAndInvalidSlotsDoNotBlock(t *testing.T) {
	root := t.TempDir()
	choose(t, root, true)
	os.MkdirAll(filepath.Join(root, "usage"), 0o700)
	for n, content := range []string{`{"binary":`,
		`{"generation":0,"usage":{"event":"layout_widgets","properties":{"widget_types":["unknown-private-widget"]}}}`,
		`{"generation":0,"usage":{"event":"app_started","properties":{"version":"1.0.0","channel":"invalid-channel"}}}`} {
		os.WriteFile(slot(root, "usage", n), []byte(content), 0o600)
	}
	if err := enqueue(root, live); err != nil {
		t.Fatal(err)
	}
	s := Start(t, Reply{200, `{"status":1}`})
	if err := deliver(t, root, s); err != nil || files(root, "usage") != 0 {
		t.Fatal(err, files(root, "usage"))
	}
	sent := s.Requests()
	if len(sent) != 1 || !strings.Contains(sent[0].Body, LiveSessionStarted) || strings.Contains(sent[0].Body, "private") {
		t.Fatal(sent)
	}
}

func TestUsageKeepsTheRustShape(t *testing.T) {
	data, _ := jsonx.Marshal(pendingUsage{3, Usage{Event: PageUsage, Page: "home", DurationSeconds: 5}})
	if string(data) != `{"generation":3,"usage":{"event":"page_usage","properties":{"duration_seconds":5,"page":"home"}}}` {
		t.Fatal(string(data))
	}
	data, _ = jsonx.Marshal(Usage{Event: UsageOptIn})
	if string(data) != `{"event":"usage_opt_in","properties":{}}` {
		t.Fatal(string(data))
	}
}

func TestRedaction(t *testing.T) {
	profiles := []string{`X:\Private\Ada Name`, "/Volumes/Data/SomePerson", `\\NAS\Profiles\Müller`, "/p"}
	for text, want := range map[string]string{
		"X:/PRIVATE/ADA NAME/a.rs /volumes/data/someperson/b.rs": "<usuario>/a.rs <usuario>/b.rs",
		`X:\Private\Ada Names\a.rs`:                              `X:\Private\Ada Names\a.rs`,
		`\\nas\profiles\MÜLLER\a.rs /p/b.rs`:                     `<usuario>\a.rs <usuario>/b.rs`,
	} {
		if got := removeProfiles(text, profiles); got != want {
			t.Error(text, got)
		}
	}
	got := CleanPaths("falló: /HOME/María/a.rs /Users/O'Neil/b.rs él+prueba@example.test eyJfixture.payload.signature bEaReR fixture-secret")
	want := "falló: <usuario>/a.rs <usuario>/b.rs <redactado> <redactado> <redactado>"
	if got != want || CleanPaths(got) != got {
		t.Fatal(got)
	}
}
