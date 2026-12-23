package bridge

import (
	"strings"
	"testing"

	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
	"vantare/core/internal/services/servicestest/fixture"
)

func TestDataSessionIsShortAndItsRoutesClosed(t *testing.T) {
	bad := []string{strings.Replace(granted, "460", "461", 1), strings.Replace(granted, `"version":1`, `"version":2`, 1),
		strings.Replace(granted, "data-fixture", "", 1), strings.Replace(granted, "data-fixture", strings.Repeat("a", 16*1024+1), 1),
		strings.Replace(granted, "550e8400-e29b-41d4-a716-446655440000", "ada", 1)}
	for _, body := range bad {
		s := Start(t, Reply{200, body})
		s.Date = "Thu, 01 Jan 1970 00:02:40 GMT"
		cfg := &Config{must(t, s.URL("functions/v1/native-account-authorize")), s.Base, "public-fixture"}
		_, err := cfg.Open(HTTP(t), fixture.Account(t, s), 160)
		IsErr(t, err, services.ErrAuthentication)
	}
	s := Start(t, Reply{200, strings.Replace(granted, "460", "160", 1)})
	a, h := fixture.Account(t, s), HTTP(t)
	cfg := &Config{must(t, s.URL("functions/v1/native-account-authorize")), s.Base, "public-fixture"}
	session, err := cfg.Open(h, a, 100)
	if err != nil {
		t.Fatal(err)
	}
	request := session.Request(h, cfg, a, 100)
	_, err = request.PilotPhoto("abc", nil)
	IsErr(t, err, services.ErrProtocol)
	_, err = request.Upload("aa/bb", []byte{1})
	IsErr(t, err, services.ErrProtocol)
	if len(s.Requests()) != 1 {
		t.Fatal("rutas cerradas")
	}
}
