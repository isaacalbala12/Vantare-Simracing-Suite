package config

import (
	"strings"
	"testing"
)

func TestAccountPortal(t *testing.T) {
	dev := "https://fixture.clerk.accounts.dev/"
	if got := AccountPortalOrigin(dev, ""); got == nil || got.String() != "https://fixture.accounts.dev/" {
		t.Fatal(got)
	}
	for _, issuer := range []string{"", dev, "https://clerk.vantare.app"} {
		if got := AccountPortalOrigin(issuer, "https://accounts.vantare.app/"); got == nil || got.String() != "https://accounts.vantare.app/" {
			t.Fatal(issuer, got)
		}
	}
	for _, issuer := range []string{"https://clerk.vantare.app", "https://clerk.accounts.dev", "https://a.b.clerk.accounts.dev"} {
		if AccountPortalOrigin(issuer, "") != nil {
			t.Error(issuer)
		}
	}
	for _, invalid := range []string{"http://accounts.vantare.app", "javascript:alert(1)",
		"https://user:password@accounts.vantare.app", "https://accounts.vantare.app/path", "https://accounts.vantare.app?key=x",
		"https://accounts.vantare.app#x", "https://accounts.vantare.app:8443", "https://127.0.0.1", "https://[::1]",
		"https://localhost", "https://bad..app", "https://-bad.app", "https://bad-.app", "https://bad_name.app"} {
		if AccountPortalOrigin("https://fixture.clerk.accounts.dev", invalid) != nil || AccountPortalOrigin(invalid, "") != nil {
			t.Error(invalid)
		}
	}
}

func TestBuildValues(t *testing.T) {
	const issuer, client, redirect = "https://example.invalid", "public-native-client", "http://127.0.0.1:47813/callback"
	got := OAuthFrom(issuer, client, redirect)
	if got == nil || got.Issuer.String() != issuer+"/" || got.ClientID != client || got.RedirectURI.String() != redirect {
		t.Fatal(got)
	}
	for present := range 7 {
		pick := func(bit int, value string) string {
			if present&bit != 0 {
				return value
			}
			return ""
		}
		if OAuthFrom(pick(1, issuer), pick(2, client), pick(4, redirect)) != nil {
			t.Error(present)
		}
	}
	for _, bad := range []string{"http://example.invalid", "https://u:p@example.invalid", "https://example.invalid/?key=x", "https://example.invalid/#x"} {
		if OAuthFrom(bad, client, redirect) != nil {
			t.Error(bad)
		}
	}
	for _, bad := range []string{" ", strings.Repeat("x", 257)} {
		if OAuthFrom(issuer, bad, redirect) != nil {
			t.Error(bad)
		}
	}
	for _, bad := range []string{"https://127.0.0.1:47813/callback", "http://localhost:47813/callback",
		"http://example.invalid/callback", "http://u:p@127.0.0.1:47813/callback",
		"http://127.0.0.1:47813/callback?key=x", "http://127.0.0.1:47813/callback#x"} {
		if OAuthFrom(issuer, client, bad) != nil {
			t.Error(bad)
		}
	}
}
