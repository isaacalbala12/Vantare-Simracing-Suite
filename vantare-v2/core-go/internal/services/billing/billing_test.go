package billing

import (
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/account"
	"vantare/core/internal/services/config"
	. "vantare/core/internal/services/servicestest"
	"vantare/core/internal/services/servicestest/fixture"
)

const monthly = ipc.BillingProductProMonthly

var identity = account.Identity{Issuer: "https://clerk.example", Subject: "user_one"}

func name(t *testing.T, who account.Identity, product ipc.BillingProduct, environment string) string {
	n, err := attemptName(who, product, environment)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// El mismo nombre que calcula Rust para que un intento pendiente sobreviva al cambio.
func TestAttemptNameMatchesRust(t *testing.T) {
	got := name(t, account.Identity{Issuer: "i", Subject: "s"}, monthly, "sandbox")
	if len(got) != 36 || got != "buy-"+strings.Map(func(r rune) rune {
		if r < 'a' || r > 'p' {
			return -1
		}
		return r
	}, got[4:]) {
		t.Fatal(got)
	}
}

func TestCorruptAttemptIsPreserved(t *testing.T) {
	for _, value := range []string{`{"id":"invalid-uuid"}`, `{"bad":"schema"}`, `not json`} {
		store := NewStore()
		key := name(t, identity, monthly, "sandbox")
		store.Docs[key] = []byte(value)
		for range 2 {
			_, err := durableAttempt(store, key)
			IsErr(t, err, services.ErrCheckoutRecovery)
			if string(store.Docs[key]) != value || !strings.Contains(err.Error(), "recuperación") {
				t.Fatal(err)
			}
		}
	}
}

func TestAttemptSurvivesRetryAndIsScoped(t *testing.T) {
	store := NewStore()
	id := func(who account.Identity, product ipc.BillingProduct, environment string) string {
		a, err := durableAttempt(store, name(t, who, product, environment))
		if err != nil || !license.UUID(a.ID) {
			t.Fatal(a, err)
		}
		return a.ID
	}
	first := id(identity, monthly, "sandbox")
	other := account.Identity{Issuer: identity.Issuer, Subject: "user_two"}
	if first != id(identity, monthly, "sandbox") || first == id(identity, ipc.BillingProductProAnnual, "sandbox") ||
		first == id(other, monthly, "sandbox") || first == id(identity, monthly, "production") {
		t.Fatal("aislamiento")
	}
}

func buy(t *testing.T, s *Server, a *account.Account, store *Store) (string, error) {
	build := config.BuildConfig{Supabase: s.Base, AnonKey: "public-fixture"}
	return Purchase(HTTP(t), build, a, 100, store, monthly, "sandbox")
}

func TestUncertainResultReusesTheAttempt(t *testing.T) {
	s := Start(t, Reply{409, `{"error":"checkout_state_uncertain"}`},
		Reply{200, `{"url":"https://sandbox.polar.sh/checkout/one","reused":true}`})
	a, store := fixture.Account(t, s), NewStore()
	_, err := buy(t, s, a, store)
	IsErr(t, err, services.ErrConflict)
	got, err := buy(t, s, a, store)
	sent := s.Requests()
	if err != nil || got != "https://sandbox.polar.sh/checkout/one" || sent[0].Body != sent[1].Body ||
		sent[0].URI != "/functions/v1/native-billing-checkout" || sent[0].Header.Get("Authorization") != "Bearer fixture-access" {
		t.Fatal(got, err)
	}
}

func TestPromotionWaitsKeepTheAttempt(t *testing.T) {
	for _, c := range []struct {
		status int
		code   string
		want   error
	}{
		{503, "promotion_checkout_recovery_pending", services.ErrCheckoutPromotionPending},
		{503, "promotion_checkout_payment_pending", services.ErrCheckoutPromotionPending},
		{503, "promotion_checkout_recovery_required", services.ErrCheckoutPromotionRecovery},
		{409, "promotion_checkout_plan_change_pending", services.ErrCheckoutPlanChangePending},
	} {
		s := Start(t, Reply{c.status, `{"error":"` + c.code + `","message":"untrusted remote prose"}`},
			Reply{200, `{"url":"https://sandbox.polar.sh/checkout/retry","reused":true}`})
		a, store := fixture.Account(t, s), NewStore()
		_, err := buy(t, s, a, store)
		IsErr(t, err, c.want)
		if !strings.Contains(err.Error(), "primer mes se conserva") || strings.Contains(err.Error(), "untrusted") {
			t.Fatal(err)
		}
		if _, err := buy(t, s, a, store); err != nil || s.Requests()[0].Body != s.Requests()[1].Body {
			t.Fatal(err)
		}
	}
}

func TestCheckoutCannotOpenAnotherAuthority(t *testing.T) {
	if _, err := CheckoutURL("https://sandbox.polar.sh/checkout/one", "sandbox"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"https://polar.sh/checkout/one", "https://sandbox.polar.sh.evil.invalid/one",
		"https://name:pass@sandbox.polar.sh/one", "http://sandbox.polar.sh/one", "https://sandbox.polar.sh:444/one"} {
		if _, err := CheckoutURL(bad, "sandbox"); err == nil {
			t.Error(bad)
		}
	}
}
