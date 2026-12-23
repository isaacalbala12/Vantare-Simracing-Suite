package services

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func local(t *testing.T, handler http.HandlerFunc) (*Http, *url.URL) {
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	base, err := ParseURL(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHTTP()
	h.EnableLoopbackForTest()
	t.Cleanup(h.Close)
	return h, base
}

func TestNoRedirectsNoRetriesBoundedSizes(t *testing.T) {
	var calls []string
	h, base := local(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/redirect":
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(302)
		case "/large":
			w.Write([]byte(strings.Repeat("x", ResponseLimit+1)))
		case "/limit":
			w.Write([]byte(strings.Repeat("x", ResponseLimit)))
		default:
			w.WriteHeader(403)
		}
	})
	at := func(path string) *url.URL {
		u, _ := Join(base, path)
		return u
	}
	denied, err := h.PostJSON(at("/denied"), map[string]int{}, "", "")
	if err != nil || denied.Success() != ErrDenied {
		t.Fatal(err)
	}
	for _, send := range []func() (*Response, error){
		func() (*Response, error) { return h.Get(at("/redirect"), "secret", "") },
		func() (*Response, error) { return h.PostForm(at("/redirect"), []Pair{{"a", "b"}}) },
	} {
		response, err := send()
		if err != nil || response.Status != 302 || response.Success() != ErrProtocol {
			t.Fatal(response, err)
		}
	}
	if _, err := h.Get(at("/large"), "", ""); err != ErrTooLarge {
		t.Fatal(err)
	}
	if response, err := h.Get(at("/limit"), "", ""); err != nil || len(response.Body) != ResponseLimit {
		t.Fatal(err)
	}
	if strings.Join(calls, " ") != "/denied /redirect /redirect /large /limit" {
		t.Fatal(calls)
	}
	if _, err := h.PostJSON(at("/denied"), strings.Repeat("x", RequestLimit), "", ""); err != ErrTooLarge {
		t.Fatal(err)
	}
}

func TestDeadlineIsBounded(t *testing.T) {
	release := make(chan struct{})
	h, base := local(t, func(http.ResponseWriter, *http.Request) { <-release })
	defer close(release)
	started := time.Now()
	_, err := h.ProfileImage(base)
	if err != ErrOffline || time.Since(started) > 4*time.Second {
		t.Fatal(err, time.Since(started))
	}
}

func TestOnlyHTTPSOutsideTests(t *testing.T) {
	h := NewHTTP()
	defer h.Close()
	for _, bad := range []string{"http://127.0.0.1:1/", "http://example.invalid/", "ftp://example.invalid/",
		"https://user@example.invalid/", "https://example.invalid/#x"} {
		u, err := ParseURL(bad)
		if err != nil {
			t.Fatal(bad, err)
		}
		if _, err := h.Get(u, "", ""); err != ErrUnconfigured {
			t.Error(bad, err)
		}
	}
	h.EnableLoopbackForTest()
	u, _ := ParseURL("http://example.invalid/")
	if _, err := h.Get(u, "", ""); err != ErrUnconfigured {
		t.Error("solo 127.0.0.1", err)
	}
}

func TestURLsAreWrittenAsRustWritesThem(t *testing.T) {
	for in, want := range map[string]string{
		"https://Clerk.Vantare.App":     "https://clerk.vantare.app/",
		"HTTPS://example.invalid:443/a": "https://example.invalid/a",
		"http://127.0.0.1:47813/cb":     "http://127.0.0.1:47813/cb",
	} {
		if u, err := ParseURL(in); err != nil || u.String() != want {
			t.Error(in, u, err)
		}
	}
}

func TestCloseCutsARequestInFlight(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(arrived)
		<-release
	}))
	defer server.Close()
	defer close(release)
	h := NewHTTP()
	h.EnableLoopbackForTest()
	u, err := ParseURL(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := h.Get(u, "", "")
		done <- err
	}()
	<-arrived
	h.Close()
	select {
	case err := <-done:
		if err != ErrOffline {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("la petición sigue viva")
	}
}
