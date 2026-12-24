// Package fixture da sesiones sintéticas a las pruebas de los demás servicios.
package fixture

import (
	"fmt"
	"testing"
	"time"

	"vantare/core/internal/services/account"
	"vantare/core/internal/services/servicestest"
)

// OAuth apunta al servidor local.
func OAuth(s *servicestest.Server) account.OAuth {
	return account.OAuth{
		Issuer: s.Base.String(), ClientID: "public-fixture", Redirect: "http://127.0.0.1:0/callback",
		Authorization: s.URL("authorize"), Token: s.URL("token"), Userinfo: s.URL("userinfo"),
	}
}

// Account es una sesión guardada de user_fixture, válida hasta 1000.
func Account(t *testing.T, s *servicestest.Server) *account.Account {
	t.Helper()
	store := servicestest.NewStore()
	store.Docs["account"] = fmt.Appendf(nil, `{"state":"SignedIn","version":1,"session":{"identity":{"issuer":%q,"subject":"user_fixture"},"client_id":"public-fixture","access":"fixture-access","refresh":"fixture-refresh","expires_at":1000}}`, s.Base.String())
	a, err := account.RestoreAt(OAuth(s), store, uint64(time.Now().UnixMilli()))
	if err != nil || a.Identity() == nil {
		t.Fatal("sesión sintética", err)
	}
	t.Cleanup(a.CancelLogin)
	return a
}
