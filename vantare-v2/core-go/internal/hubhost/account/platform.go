package account

// Destinos cerrados: ninguna URL llega como argumento desde la interfaz.

import (
	"slices"
	"strings"
	"unicode"

	"vantare/core/internal/services"
	"vantare/core/internal/services/config"
)

// PortalURL es el portal de cuenta de producción; se fija al compilar con
// -ldflags "-X vantare/core/internal/hubhost/account.PortalURL=…".
var PortalURL = ""

var checkoutHosts = []string{"polar.sh", "sandbox.polar.sh"}

func portal() string {
	u := config.AccountPortalOrigin(services.ClerkIssuer, PortalURL)
	if u == nil {
		return ""
	}
	u.Path, u.RawPath = "/user", ""
	return u.String()
}

// normalized devuelve raw en su forma canónica si es HTTPS de un host permitido.
func normalized(raw string, hosts []string) (string, bool) {
	const limit = 16 * 1024
	if len(raw) > limit || len(raw) < 8 || !strings.EqualFold(raw[:8], "https://") ||
		strings.ContainsFunc(raw, unicode.IsControl) || strings.ContainsAny(raw, `#\`) {
		return "", false
	}
	u, err := services.ParseURL(raw)
	if err != nil || u.User != nil || u.Scheme != "https" {
		return "", false
	}
	u = u.ResolveReference(u) // quita los segmentos de punto
	if u.Port() != "" || !slices.Contains(hosts, u.Hostname()) {
		return "", false
	}
	// Un punto codificado (%2e) no puede quedar como ruta ambigua.
	for segment := range strings.SplitSeq(u.Path, "/") {
		if segment == "." || segment == ".." {
			return "", false
		}
	}
	out := u.String()
	return out, len(out) <= limit
}

func checkoutURL(raw string) (string, bool) {
	out, ok := normalized(raw, checkoutHosts)
	if !ok {
		return "", false
	}
	u, err := services.ParseURL(out)
	return out, err == nil && strings.HasPrefix(u.Path, "/checkout/")
}

func portalHosts() []string {
	u := config.AccountPortalOrigin(services.ClerkIssuer, PortalURL)
	if u == nil {
		return nil
	}
	return []string{u.Hostname()}
}

// loginURL admite solo el issuer de esta build.
func loginURL(raw, issuer string) (string, bool) {
	u, err := config.RemoteURL(issuer)
	if err != nil {
		return "", false
	}
	return normalized(raw, []string{u.Hostname()})
}

func clipboardConfigured() bool {
	_, err := config.RemoteURL(services.ClerkIssuer)
	return err == nil
}
