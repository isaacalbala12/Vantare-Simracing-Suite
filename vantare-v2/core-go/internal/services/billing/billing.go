// Package billing abre el checkout de Polar con un intento duradero.
package billing

import (
	"crypto/sha256"
	"errors"
	"net/url"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/account"
	"vantare/core/internal/services/config"
)

type attempt struct {
	ID string `json:"id"`
}

// attemptName aísla cuenta, producto y entorno; el almacén solo admite letras.
func attemptName(identity account.Identity, product ipc.BillingProduct, environment string) (string, error) {
	scope, err := jsonx.Marshal([]string{identity.Issuer, identity.Subject, string(product), environment})
	if err != nil {
		return "", services.ErrProtocol
	}
	hash := sha256.Sum256(scope)
	name := []byte("buy-")
	for _, b := range hash[:16] {
		name = append(name, 'a'+b>>4, 'a'+b&15)
	}
	return string(name), nil
}

// durableAttempt se guarda antes de la red y nunca se recrea tras un resultado
// desconocido. Lo ilegible se conserva para recuperación asistida.
func durableAttempt(store services.Store, name string) (attempt, error) {
	var value attempt
	err := services.Required(store, name, &value)
	switch {
	case err == nil && license.UUID(value.ID):
		return value, nil
	case errors.Is(err, services.ErrNotFound):
		hex, err := services.RandomID()
		if err != nil {
			return value, err
		}
		value.ID = hex[:8] + "-" + hex[8:12] + "-" + hex[12:16] + "-" + hex[16:20] + "-" + hex[20:32]
		return value, store.Save(name, value)
	}
	return value, services.ErrCheckoutRecovery
}

// CheckoutURL solo admite el Polar del entorno.
func CheckoutURL(raw, environment string) (string, error) {
	host := map[string]string{"sandbox": "sandbox.polar.sh", "production": "polar.sh"}[environment]
	if host == "" {
		return "", services.ErrUnconfigured
	}
	u, err := services.ParseURL(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() != host || u.User != nil || u.Port() != "" {
		return "", services.ErrProtocol
	}
	return u.String(), nil
}

// Purchase devuelve la URL de pago.
func Purchase(h *services.Http, build config.BuildConfig, a *account.Account, now uint64, store services.Store,
	product ipc.BillingProduct, environment string) (string, error) {
	if environment != "sandbox" && environment != "production" {
		return "", services.ErrUnconfigured
	}
	if build.Supabase == nil {
		return "", services.ErrUnconfigured
	}
	var endpoint *url.URL
	endpoint, err := services.Join(build.Supabase, "functions/v1/native-billing-checkout")
	if err != nil {
		return "", err
	}
	identity := a.Identity()
	if identity == nil {
		return "", services.ErrAuthentication
	}
	name, err := attemptName(*identity, product, environment)
	if err != nil {
		return "", err
	}
	current, err := durableAttempt(store, name)
	if err != nil {
		return "", err
	}
	bearer, err := a.Bearer(now)
	if err != nil {
		return "", err
	}
	response, err := h.PostJSON(endpoint, struct {
		AttemptID string             `json:"attemptId"`
		Product   ipc.BillingProduct `json:"productKey"`
	}{current.ID, product}, bearer, build.AnonKey)
	if err != nil {
		return "", err
	}
	if response.Status == 409 || response.Status == 503 {
		var rejected struct {
			Error *string `json:"error"`
		}
		if response.JSON(&rejected) == nil && rejected.Error != nil {
			switch code := *rejected.Error; {
			case response.Status == 409 && code == "checkout_attempt_expired":
				if err := store.Remove(name); err != nil {
					return "", err
				}
			case response.Status == 409 && code == "promotion_checkout_plan_change_pending":
				return "", services.ErrCheckoutPlanChangePending
			case response.Status == 503 && (code == "promotion_checkout_recovery_pending" || code == "promotion_checkout_payment_pending"):
				return "", services.ErrCheckoutPromotionPending
			case response.Status == 503 && code == "promotion_checkout_recovery_required":
				return "", services.ErrCheckoutPromotionRecovery
			}
		}
	}
	if err := response.Success(); err != nil {
		return "", err
	}
	var checkout struct {
		URL    string `json:"url"`
		Reused bool   `json:"reused"`
	}
	if strict.Unmarshal(response.Body, &checkout) != nil {
		return "", services.ErrProtocol
	}
	return CheckoutURL(checkout.URL, environment)
}
