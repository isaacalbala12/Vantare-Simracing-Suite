package billing

import (
	"testing"

	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
	"vantare/core/internal/services/servicestest/fixture"
)

func TestAnExpiredAttemptIsReplaced(t *testing.T) {
	s := Start(t, Reply{409, `{"error":"checkout_attempt_expired"}`},
		Reply{200, `{"url":"https://sandbox.polar.sh/checkout/two","reused":false}`})
	a, store := fixture.Account(t, s), NewStore()
	_, err := buy(t, s, a, store)
	IsErr(t, err, services.ErrConflict)
	if _, err := buy(t, s, a, store); err != nil || s.Requests()[0].Body == s.Requests()[1].Body {
		t.Fatal("intento nuevo", err)
	}
}
