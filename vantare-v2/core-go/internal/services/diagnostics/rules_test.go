package diagnostics

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

// Lo que quedó recogido sin permiso no revive al concederlo.
func TestGrantingDiscardsWhatWasCollectedWithoutPermission(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "usage"), 0o700); err != nil {
		t.Fatal(err)
	}
	left := []string{slot(root, "usage", 0), filepath.Join(root, "anonymous-id")}
	for _, path := range left {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	choose(t, root, true)
	for _, path := range left {
		if exists(path) {
			t.Error("sigue", path)
		}
	}
}

// El permiso no puede cambiar mientras sale un envío.
func TestConsentIsLockedWhileSending(t *testing.T) {
	root := t.TempDir()
	choose(t, root, true)
	if err := writeCrash(root); err != nil {
		t.Fatal(err)
	}
	var during error
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unlock, err := consentLock(root)
		if during = err; err == nil {
			unlock()
		}
		io.WriteString(w, `{"status":"Ok"}`)
	}))
	defer server.Close()
	target, err := services.ParseURL(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := flush(context.Background(), root, HTTP(t), target, "public-test"); err != nil {
		t.Fatal(err)
	}
	IsErr(t, during, services.ErrBusy)
}
