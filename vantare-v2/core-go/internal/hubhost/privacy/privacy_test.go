package privacy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/filestest"
	"vantare/core/internal/hubhost/module"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "privacy") {
		switch {
		case m.Where == "request" && m.Name == "privacy.update":
			corpustest.Roundtrip(t, m.Name, m.Body, &UpdateParams{})
		case m.Where == "request" && m.Name == "mail.set":
			corpustest.Roundtrip(t, m.Name, m.Body, &MailParams{})
		case m.Where == "request":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
		case m.Where == "response" && m.Name == "privacy.policy":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct {
				Accepted bool `json:"accepted"`
			}{})
		case m.Where == "response" && (m.Name == "mail.get" || m.Name == "mail.set"):
			corpustest.Roundtrip(t, m.Name, m.Body, &struct {
				Value Mail `json:"value"`
			}{})
		case m.Where == "response":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct {
				Value View `json:"value"`
			}{})
		case m.Where == "failure" && (m.Name == "privacyConflict" || m.Name == "privacyCleanup"):
			corpustest.Roundtrip(t, m.Name, m.Body, &Current{})
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
		}
	}
}

// engine es un motor mínimo sobre el mismo archivo.
type engine struct {
	root          string
	busy, cleanup error
}

func (e *engine) Root() (string, error) { return e.root, nil }
func (e *engine) Configured() bool      { return false }
func (e *engine) Load(root string) (Choice, error) {
	var c Choice
	data, err := os.ReadFile(filepath.Join(root, File))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &c)
	}
	c.Crashes, c.Usage = c.Crashes && c.CrashesDecided, c.Usage && c.UsageDecided
	return c, err
}
func (e *engine) DiscardDisabled(string, Choice) error { return e.busy }
func (e *engine) Save(_ string, next Choice, persist func(Choice) error) (Choice, error) {
	if e.busy != nil {
		return Choice{}, e.busy
	}
	if err := persist(next); err != nil {
		return Choice{}, err
	}
	return next, e.cleanup
}

func kind(err error) string {
	var e *module.Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

func TestChoicesAreExplicitAndGuardedByRevision(t *testing.T) {
	root := t.TempDir()
	e := &engine{root: root}
	files := &filestest.Files{}
	s := Open(files, e, root)
	first := s.View().Revision
	view, err := s.Update(Patch{"crashes", true}, first)
	if err != nil || !view.Crashes || view.UsageDecided {
		t.Fatal(err, view)
	}
	external := s.value
	external.Usage, external.UsageDecided = true, true
	data, _ := json.Marshal(external)
	os.WriteFile(filepath.Join(root, File), data, 0o644)
	if _, err := s.Update(Patch{"crashes", false}, view.Revision); kind(err) != "privacyConflict" {
		t.Fatal(err)
	}
	view, err = s.Update(Patch{"crashes", false}, s.View().Revision)
	if err != nil || view.Crashes || !view.Usage {
		t.Fatal("the other permission is kept", err, view)
	}
	e.cleanup = errors.New("obstruction")
	if _, err := s.Update(Patch{"crashes", true}, view.Revision); kind(err) != "privacyCleanup" || !s.View().Crashes || !s.View().CleanupPending {
		t.Fatal("a durable choice is not a conflict", err)
	}
	e.busy, e.cleanup = module.ErrFileBusy, nil
	view = s.Refresh()
	if !view.CleanupBusy || view.Protected {
		t.Fatal(view)
	}
	if _, err := s.Update(Patch{"usage", false}, view.Revision); kind(err) != "busy" {
		t.Fatal(err)
	}
	e.busy = nil
	files.Fail = errors.New("locked")
	if _, err := s.Update(Patch{"usage", false}, s.View().Revision); kind(err) != "io" || !s.View().Usage {
		t.Fatal("a failed write keeps the confirmed choice", err)
	}
}

func TestPrivateSessionOnlyWithoutAnyPermission(t *testing.T) {
	root := t.TempDir()
	s := Open(&filestest.Files{}, &engine{root: root}, root)
	if err := s.EnterPrivate(); err != nil || !s.PrivateActive() || !s.View().CrashesDecided || s.View().Crashes {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, File), []byte(`{"crashes":true,"usage":false}`), 0o644)
	if s.Refresh(); s.PrivateActive() || s.EnterPrivate() != module.ErrDenied {
		t.Fatal("an old yes revokes the private session")
	}
}

func TestTheOldDocumentIsAdoptedOnce(t *testing.T) {
	data, shared := t.TempDir(), t.TempDir()
	old := `{"crashes":true,"usage":false,"crashes_decided":true}`
	os.WriteFile(filepath.Join(data, File), []byte(old), 0o644)
	s := Open(&filestest.Files{}, &engine{root: shared}, data)
	if !s.View().Crashes {
		t.Fatal("adopted")
	}
	// Revocar no puede resucitar el sí antiguo.
	os.Remove(filepath.Join(shared, File))
	if Open(&filestest.Files{}, &engine{root: shared}, data).View().Crashes {
		t.Fatal("adopted twice")
	}
}
