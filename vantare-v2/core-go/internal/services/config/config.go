// Package config lee la configuración pública fijada al compilar. OAuth nativo
// no se inventa a partir de ninguna otra clave.
package config

import (
	"net"
	"net/url"
	"strings"

	"vantare/core/internal/services"
)

// OAuthBuild son los tres valores públicos del cliente nativo.
type OAuthBuild struct {
	Issuer      *url.URL
	ClientID    string
	RedirectURI *url.URL
}

// BuildConfig es la configuración del binario.
type BuildConfig struct {
	Supabase    *url.URL
	AnonKey     string
	LicenseKeys string
	Channel     string
	NativeOAuth *OAuthBuild
}

// Load lee los valores compilados.
func Load() BuildConfig {
	supabase, _ := RemoteURL(services.SupabaseURL)
	return BuildConfig{
		Supabase:    supabase,
		AnonKey:     services.SupabaseAnonKey,
		LicenseKeys: services.LicensePublicKeys,
		Channel:     services.Channel,
		NativeOAuth: OAuthFrom(services.ClerkIssuer, services.ClerkClientID, services.ClerkRedirect),
	}
}

// OAuthFrom valida los valores públicos; nil si falta o sobra algo.
func OAuthFrom(issuer, clientID, redirect string) *OAuthBuild {
	issuerURL, err := RemoteURL(issuer)
	if err != nil || strings.TrimSpace(clientID) == "" || len(clientID) > 256 {
		return nil
	}
	redirectURL, err := services.ParseURL(redirect)
	if err != nil || redirectURL.Scheme != "http" || redirectURL.Hostname() != "127.0.0.1" || !services.Plain(redirectURL) {
		return nil
	}
	return &OAuthBuild{issuerURL, clientID, redirectURL}
}

// RemoteURL exige HTTPS sin credenciales, consulta ni fragmento.
func RemoteURL(text string) (*url.URL, error) {
	u, err := services.ParseURL(text)
	if err != nil || u.Scheme != "https" || !services.Plain(u) {
		return nil, services.ErrUnconfigured
	}
	return u, nil
}

// AccountPortalOrigin: producción lo fija; solo desarrollo lo deriva del issuer.
func AccountPortalOrigin(issuer, portal string) *url.URL {
	origin := func(text string) *url.URL {
		u, err := RemoteURL(text)
		if err != nil || u.Path != "/" || u.Port() != "" {
			return nil
		}
		host := u.Hostname()
		if net.ParseIP(host) != nil || !strings.Contains(host, ".") || len(host) > 253 {
			return nil
		}
		for label := range strings.SplitSeq(host, ".") {
			if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' ||
				strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
				return nil
			}
		}
		return u
	}
	if portal != "" {
		return origin(portal) // una configuración inválida no cae a otra instancia
	}
	u := origin(issuer)
	if u == nil {
		return nil
	}
	instance, ok := strings.CutSuffix(u.Hostname(), ".clerk.accounts.dev")
	if !ok || instance == "" || strings.Contains(instance, ".") {
		return nil
	}
	return origin("https://" + instance + ".accounts.dev")
}
