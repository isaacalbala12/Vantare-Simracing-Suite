package account

import (
	"fmt"
	"strings"
	"testing"

	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

func TestTheCallbackOnlyReturnsToThisMachine(t *testing.T) {
	for _, bad := range []string{"http://localhost:0/callback", "http://192.0.2.1/callback", "https://127.0.0.1/callback"} {
		s := Start(t)
		s.Script(Reply{200, fmt.Sprintf(`{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"userinfo_endpoint":%q,"code_challenge_methods_supported":["S256"]}`,
			s.Base, s.URL("authorize"), s.URL("token"), s.URL("userinfo"))})
		redirect, _ := services.ParseURL(bad)
		_, err := Discover(HTTP(t), s.Base, "fixture", redirect)
		IsErr(t, err, services.ErrUnconfigured)
	}
}

func TestASignInNeedsARefreshTokenAndABoundedSubject(t *testing.T) {
	long := Reply{200, `{"sub":"` + strings.Repeat("a", 257) + `"}`}
	noRefresh := Reply{200, `{"access_token":"a","expires_in":60,"token_type":"Bearer"}`}
	for _, c := range []struct {
		replies []Reply
		want    error
	}{{[]Reply{tokens("a", "r"), long}, services.ErrAuthentication}, {[]Reply{noRefresh, user}, services.ErrProtocol}} {
		s := Start(t, c.replies...)
		a, err := InMemory(testOAuth(s, ""))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.CancelLogin)
		params := begin(t, a)
		callback(t, params, "")
		_, err = poll(t, a).Run(HTTP(t), 100)
		IsErr(t, err, c.want)
	}
}
