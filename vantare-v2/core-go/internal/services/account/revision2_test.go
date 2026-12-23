package account

import (
	"errors"
	"testing"

	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

// Internet se cae entre la rotación del token y el perfil: el servidor ya no
// admite el anterior y el nuevo se ha tirado.
func TestRevision2ALostConnectionAfterRotationKeepsTheSession(t *testing.T) {
	s, store := Start(t, tokens("access-new", "refresh-new"), Reply{503, "{}"}, Reply{400, `{"error":"invalid_grant"}`}), NewStore()
	a := fixture(t, s, store)
	h := HTTP(t)
	first, err := a.Refresh()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = first.Run(h, 900); !errors.Is(err, services.ErrOffline) {
		t.Fatal(err)
	}
	second, err := a.Refresh()
	if err != nil {
		t.Fatal(err)
	}
	_, err = second.Run(h, 960)
	sent := form(t, s.Requests()[2]).Get("refresh_token")
	if sent != "refresh-new" || errors.Is(err, services.ErrAuthentication) {
		t.Errorf("se reenvía %q y la respuesta obliga a iniciar sesión: %v", sent, err)
	}
}
