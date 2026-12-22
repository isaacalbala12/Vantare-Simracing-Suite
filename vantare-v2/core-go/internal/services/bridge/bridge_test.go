package bridge

import (
	"net/url"
	"strings"
	"testing"

	"vantare/core/internal/services"
	"vantare/core/internal/services/config"
	. "vantare/core/internal/services/servicestest"
	"vantare/core/internal/services/servicestest/fixture"
)

const granted = `{"version":1,"account_id":"550e8400-e29b-41d4-a716-446655440000","data_access_token":"data-fixture","expires_at":460}`

func TestServerDateBoundsTheDataToken(t *testing.T) {
	for _, c := range []struct {
		local uint64
		ok    bool
	}{{100, true}, {368, true}, {432, true}, {700, true}, {701, false}, {99, false}} {
		s := Start(t, Reply{200, granted})
		s.Date = "Thu, 01 Jan 1970 00:06:40 GMT"
		a := fixture.Account(t, s)
		cfg := &Config{must(t, s.URL("functions/v1/native-account-authorize")), s.Base, "public-fixture"}
		session, err := cfg.Open(HTTP(t), a, c.local)
		if !c.ok {
			IsErr(t, err, services.ErrClock)
			continue
		}
		if err != nil || !session.Valid(a, c.local+59) || session.Valid(a, c.local+60) {
			t.Fatal(c.local, err)
		}
	}
}

func must(t *testing.T, text string) *url.URL {
	u, err := services.ParseURL(text)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestOAuthOnlyReachesTheExactAuthorize(t *testing.T) {
	s := Start(t, Reply{200, strings.Replace(granted, "460", "160", 1)}, Reply{401, "{}"})
	a := fixture.Account(t, s)
	h := HTTP(t)
	for _, path := range []string{"rest/v1/rpc/testing_center_submit_report", "storage/v1/object/x",
		"functions/v1/license-credential", "functions/v1/native-account-authorize/", "functions/v1/native-account-authorize?x=1", ""} {
		_, err := (&Config{must(t, s.URL(path)), s.Base, "public-fixture"}).Open(h, a, 100)
		IsErr(t, err, services.ErrBridgeUnconfigured)
	}
	cfg := &Config{must(t, s.URL("functions/v1/native-account-authorize")), s.Base, "public-fixture"}
	session, err := cfg.Open(h, a, 100)
	if err != nil {
		t.Fatal(err)
	}
	_, err = cfg.Open(h, a, 100)
	IsErr(t, err, services.ErrAuthentication)
	request := session.Request(h, cfg, a, 100)
	_, err = request.Post("rest/v1/rpc/other", nil)
	IsErr(t, err, services.ErrProtocol)
	_, err = request.PilotPhoto("../x", nil)
	IsErr(t, err, services.ErrProtocol)
	_, err = request.Upload("v1/..", []byte{1})
	IsErr(t, err, services.ErrProtocol)
	a.CancelLogin()
	IsErr(t, request.Check(), services.ErrAuthentication)
	sent := s.Requests()
	if len(sent) != 2 {
		t.Fatal(len(sent))
	}
	for _, r := range sent {
		if r.URI != "/functions/v1/native-account-authorize" || r.Header.Get("Authorization") != "Bearer fixture-access" ||
			r.Header.Get("Apikey") != "" || r.Body != `{"version":1}` {
			t.Fatal(r.URI, r.Body)
		}
	}
}

func TestBridgeNeedsCompleteConfiguration(t *testing.T) {
	build := config.BuildConfig{Supabase: must(t, "https://data.example.invalid/"), AnonKey: "public-fixture"}
	const endpoint = "https://api.example.invalid/v1/native-account/authorize"
	if FromBuild(build, endpoint) == nil || FromBuild(build, "https://data.example.invalid/functions/v1/native-account-authorize") == nil {
		t.Fatal("completo")
	}
	for _, bad := range []string{"", "http://api.example.invalid", "https://data.example.invalid/authorize"} {
		if FromBuild(build, bad) != nil {
			t.Error(bad)
		}
	}
	build.AnonKey = " "
	if FromBuild(build, endpoint) != nil {
		t.Error("sin clave")
	}
	build.AnonKey, build.Supabase = "public-fixture", nil
	if FromBuild(build, endpoint) != nil {
		t.Error("sin datos")
	}
}
